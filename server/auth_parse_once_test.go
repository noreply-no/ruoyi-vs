package server

import (
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// parseJWTClaims 必须与原来的 verifyJWT + parseTokenClaims 两次调用完全等价：
// 校验结果（签名/过期/算法）一致，iat/jti 提取一致。requireAuth 用它替换
// 双解析后，鉴权判断不能有任何行为变化。
func TestParseJWTClaimsEquivalentToDoubleParse(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	now := time.Now()

	mk := func(claims jwt.MapClaims) string {
		s, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(key)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}

	valid := jwt.MapClaims{
		"sub": "RUOYI", "iat": now.Unix(), "exp": now.Add(time.Hour).Unix(),
		"jti": "abc-123",
	}
	expired := jwt.MapClaims{
		"sub": "RUOYI", "iat": now.Add(-2 * time.Hour).Unix(),
		"exp": now.Add(-time.Hour).Unix(), "jti": "expired-1",
	}
	noClaims := jwt.MapClaims{"sub": "RUOYI", "exp": now.Add(time.Hour).Unix()}

	cases := []struct {
		name string
		tok  string
		key  []byte
	}{
		{"valid", mk(valid), key},
		{"expired", mk(expired), key},
		{"missing-iat-jti", mk(noClaims), key},
		{"wrong-key", mk(valid), []byte("another-key-another-key-32byte!")},
		{"empty", "", key},
		{"garbage", "not.a.jwt", key},
		{"two-segments", "aaa.bbb", key},
		{"four-segments", "a.b.c.d", key},
		{"json-number-iat", mk(jwt.MapClaims{
			"iat": now.Unix(), "exp": now.Add(time.Hour).Unix(), "jti": float64(42),
		}), key},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// 原实现
			wantOK := verifyJWT(tc.tok, tc.key)
			wantIAT, wantJTI, _ := parseTokenClaims(tc.tok, tc.key)
			// 新实现
			gotIAT, gotJTI, gotOK := parseJWTClaims(tc.tok, tc.key)

			if gotOK != wantOK {
				t.Fatalf("ok mismatch: got %v want %v", gotOK, wantOK)
			}
			if gotIAT != wantIAT || gotJTI != wantJTI {
				t.Fatalf("claims mismatch: got (iat=%d, jti=%q) want (iat=%d, jti=%q)",
					gotIAT, gotJTI, wantIAT, wantJTI)
			}
		})
	}
}

// parseTokenClaims 对 jti 为 JSON 数字（非字符串）时应忽略；parseJWTClaims 同样。
func TestParseJWTClaimsJtiTypeMismatch(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	tok, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"sub": "RUOYI", "iat": time.Now().Unix(),
		"exp": time.Now().Add(time.Hour).Unix(), "jti": 12345,
	}).SignedString(key)
	if err != nil {
		t.Fatal(err)
	}
	wantIAT, wantJTI, _ := parseTokenClaims(tok, key)
	gotIAT, gotJTI, gotOK := parseJWTClaims(tok, key)
	if !gotOK || gotIAT != wantIAT || gotJTI != wantJTI {
		t.Fatalf("got (%d, %q, %v) want (%d, %q, true)", gotIAT, gotJTI, gotOK, wantIAT, wantJTI)
	}
}
