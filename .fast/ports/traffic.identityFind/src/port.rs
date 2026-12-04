//! Rust port of traffic.identityFind (traffic/idscan_match.go:23).
//!
//! `bytes.Index` finds the first occurrence, then the Go original retries one
//! byte past any candidate rejected by the boundary check. We keep that retry
//! loop exactly: a rejected candidate can overlap the next valid one (e.g.
//! pattern "aa" in "baaa" where the first match has a word byte before it).

fn is_identity_word_byte(c: u8) -> bool {
    c.is_ascii_alphanumeric()
}

fn identity_boundary_ok(hay: &[u8], start: usize, end: usize) -> bool {
    if start > 0 && is_identity_word_byte(hay[start - 1]) {
        return false;
    }
    if end < hay.len() && is_identity_word_byte(hay[end]) {
        return false;
    }
    true
}

pub fn identityFind(hay: Vec<u8>, pat: Vec<u8>, boundary: bool) -> Result<i64, String> {
    let plen = pat.len();
    if plen == 0 || plen > hay.len() {
        return Ok(-1);
    }

    // No boundary constraint: a single first-occurrence scan is enough.
    if !boundary {
        return Ok(match hay.windows(plen).position(|w| w == pat) {
            Some(i) => i as i64,
            None => -1,
        });
    }

    let mut pos = 0usize;
    let limit = hay.len() - plen;
    while pos <= limit {
        let found = hay[pos..].windows(plen).position(|w| w == pat);
        match found {
            None => return Ok(-1),
            Some(i) => {
                let start = pos + i;
                let end = start + plen;
                if identity_boundary_ok(&hay, start, end) {
                    return Ok(start as i64);
                }
                pos = start + 1;
            }
        }
    }
    Ok(-1)
}
