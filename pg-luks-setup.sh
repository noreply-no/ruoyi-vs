#!/usr/bin/env bash
# ============================================================================
# 新建 LUKS 加密卷 + 全新 PostgreSQL 容器
# 适用于: 不需要旧数据（可从备份还原），只要一个加密的 PostgreSQL
#
# 效果:
#   - 数据库文件存放在 LUKS 加密卷，磁盘/dump 泄露 = 密文
#   - 应用连接串不变（localhost:65533，密码不变）
#   - 容器名不变（system），但数据是全新的空库
#
# 用法: sudo bash pg-luks-setup.sh
# 如需旧数据: 脚本末尾给还原命令
# ============================================================================
set -euo pipefail
log(){ echo "[pg-luks] $*"; }

# ---------------------------------------------------------------- config（与你的原命令一致）
CONTAINER="${PG_CONTAINER:-system}"
PG_PASS='123wsfdf@'
PORT="${PG_PORT:-65533}"
IMG="${PG_IMG_FILE:-/var/lib/pgdata-encrypted.img}"
SIZE_GB="${PG_SIZE_GB:-40}"
MAPPER="pgdata_encrypted"
MOUNT="${PG_MOUNT:-/var/lib/postgresql-encrypted}"
KEYFILE="${PG_KEYFILE:-/etc/pg-luks.key}"

log "container=$CONTAINER port=$PORT img=$IMG size=${SIZE_GB}GB mount=$MOUNT"

# ---------------------------------------------------------------- preflight
if ! command -v cryptsetup >/dev/null 2>&1; then
  log "ERROR: cryptsetup 未安装"
  log "  Debian/Ubuntu: apt update && apt install -y cryptsetup"
  log "  CentOS/RHEL:   dnf install -y cryptsetup"
  exit 1
fi
if [ "$(id -u)" -ne 0 ]; then log "ERROR: 需要 root（sudo bash）"; exit 1; fi
if ! command -v docker >/dev/null 2>&1; then log "ERROR: docker 未找到"; exit 1; fi
AVAIL_KB=$(df -Pk "$(dirname "$IMG")" | tail -1 | awk '{print $4}')
NEED_KB=$((SIZE_GB*1024*1024))
log "disk available: $((AVAIL_KB/1024/1024))GB, need ${SIZE_GB}GB"
if [ "$AVAIL_KB" -lt "$NEED_KB" ]; then log "ERROR: 磁盘空间不足"; exit 1; fi

# ---------------------------------------------------------------- stop old container
if docker ps -a --format '{{.Names}}' | grep -qx "$CONTAINER"; then
  log "stopping & removing old container $CONTAINER (data in old volume pgdata untouched)"
  docker stop "$CONTAINER" >/dev/null 2>&1 || true
  docker rm "$CONTAINER" >/dev/null 2>&1 || true
fi

# ---------------------------------------------------------------- create LUKS image
if [ -f "$IMG" ]; then
  log "ERROR: $IMG 已存在，为避免误操作请先手工确认/删除"
  exit 1
fi
log "creating ${SIZE_GB}GB sparse image"
mkdir -p "$(dirname "$IMG")"
fallocate -l "${SIZE_GB}G" "$IMG"

log "=== LUKS 口令设置 ==="
log "选一个强口令。之后每次重启都要用它解锁（除非存了 keyfile）"
if [ -n "${PG_PASSPHRASE:-}" ]; then
  printf '%s' "$PG_PASSPHRASE" | cryptsetup luksFormat "$IMG" -
  SAVE_KEY=y
  printf '%s' "$PG_PASSPHRASE" > "$KEYFILE"; chmod 600 "$KEYFILE"
else
  cryptsetup luksFormat "$IMG"
  read -rsp "把口令存入 keyfile $KEYFILE 以便重启自动解锁? [Y/n]: " ans; echo
  SAVE_KEY="${ans:-y}"
  if [ "$SAVE_KEY" = "y" ] || [ "$SAVE_KEY" = "Y" ]; then
    read -rsp "再次输入口令: " pass2; echo
    printf '%s' "$pass2" > "$KEYFILE"; chmod 600 "$KEYFILE"
    log "keyfile: $KEYFILE (chmod 600 — 只 root 可读)"
    log "⚠️  为安全起见，keyfile 最好放在与加密卷不同的磁盘/分区"
  fi
fi

# ---------------------------------------------------------------- unlock & format
log "unlocking LUKS"
if [ -f "$KEYFILE" ]; then
  cryptsetup luksOpen "$IMG" "$MAPPER" --key-file "$KEYFILE"
else
  cryptsetup luksOpen "$IMG" "$MAPPER"
fi
[ -e "/dev/mapper/$MAPPER" ] || { log "ERROR: luksOpen 失败"; exit 1; }

log "formatting ext4"
mkfs.ext4 -F "/dev/mapper/$MAPPER" >/dev/null

mkdir -p "$MOUNT"
mount "/dev/mapper/$MAPPER" "$MOUNT"
log "mounted at $MOUNT"

# postgres 容器内 uid=999
chown -R 999:999 "$MOUNT"
chmod 700 "$MOUNT"

# ---------------------------------------------------------------- new container
log "creating new encrypted PostgreSQL container"
# 注意: postgres:18 的 PGDATA 默认是 /var/lib/postgresql/18/docker，
# 我们把加密卷挂到 /var/lib/postgresql，让容器自己在其下建 18/docker。
docker run -d --name "$CONTAINER" \
  -e "POSTGRES_PASSWORD=${PG_PASS}" \
  -v "${MOUNT}:/var/lib/postgresql" \
  -p "${PORT}:5432" \
  postgres:18 \
  -c idle_in_transaction_session_timeout=60000 >/dev/null

log "waiting for postgres to initialize..."
OK=0
for i in $(seq 1 60); do
  if docker exec "$CONTAINER" pg_isready -U postgres >/dev/null 2>&1; then OK=1; break; fi
  sleep 2
done
if [ "$OK" -ne 1 ]; then
  log "ERROR: PostgreSQL 未就绪。查看日志: sudo docker logs $CONTAINER"
  exit 1
fi

# ---------------------------------------------------------------- verify
log "PWDATA: $(docker exec "$CONTAINER" sh -c 'echo $PGDATA')"
log "data_directory: $(docker exec "$CONTAINER" psql -U postgres -Atc 'SHOW data_directory')"
log "databases:"
docker exec "$CONTAINER" psql -U postgres -Atc \
  "SELECT datname FROM pg_database WHERE datistemplate=false ORDER BY 1" | sed 's/^/  /'

# 验证数据确实落在加密卷上
USED=$(du -sh "$MOUNT" 2>/dev/null | cut -f1)
log "encrypted volume data size: $USED"
if [ "$USED" = "0" ] || [ -z "$USED" ]; then log "ERROR: 加密卷上没有数据，检查挂载"; exit 1; fi

log ""
log "=== ✅ 完成 ==="
log "PostgreSQL 现在运行在 LUKS 加密卷上"
log "  连接: localhost:${PORT}  用户 postgres  密码 ${PG_PASS}"
log "  加密卷: $IMG"
log "  挂载点: $MOUNT"
log "  keyfile: ${KEYFILE:-无（每次手工输入口令）}"
log ""
log "如需还原旧数据（从你的备份）:"
log "  sudo docker exec -i $CONTAINER psql -U postgres < /path/to/backup.sql"
log "  或: sudo docker cp backup.dump $CONTAINER:/tmp/ && sudo docker exec $CONTAINER pg_restore -U postgres -d <db> /tmp/backup.dump"
log ""
log "=== 重启后如何恢复 ==="
log "  # 有 keyfile:"
log "  sudo cryptsetup luksOpen $IMG $MAPPER --key-file $KEYFILE"
log "  sudo mount /dev/mapper/$MAPPER $MOUNT"
log "  sudo docker start $CONTAINER"
log "  # 无 keyfile: luksOpen 时不加 --key-file，会提示输入口令"
