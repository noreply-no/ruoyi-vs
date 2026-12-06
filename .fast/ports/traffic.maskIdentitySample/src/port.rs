//! Rust port of traffic.maskIdentitySample (traffic/idscan_redact.go:141).
//!
//! The Go original runs seven RE2 regexes in sequence over the snippet. This
//! port keeps the same patterns, the same replacement order and the same
//! leftmost-first match semantics. Two differences between RE2 and the Rust
//! regex crate matter here and are handled explicitly:
//!
//!   * Go's `\b` is an ASCII word boundary, Rust's is Unicode-aware by default.
//!     We use `(?-u:\b)` to get the ASCII behaviour back.
//!   * Go's `\s` is exactly `[\t\n\f\r ]`, Rust's includes more Unicode
//!     whitespace. We spell the ASCII class out.

use regex::{Captures, Regex};
use std::sync::OnceLock;

fn re(pattern: &'static str) -> &'static Regex {
    // Each call site has its own OnceLock, so this is a cheap static lookup.
    static HEADER: OnceLock<Regex> = OnceLock::new();
    static KV: OnceLock<Regex> = OnceLock::new();
    static JWT: OnceLock<Regex> = OnceLock::new();
    static HEX: OnceLock<Regex> = OnceLock::new();
    static B64: OnceLock<Regex> = OnceLock::new();
    static EMAIL: OnceLock<Regex> = OnceLock::new();
    static USER: OnceLock<Regex> = OnceLock::new();
    let slot = match pattern {
        "header" => &HEADER,
        "kv" => &KV,
        "jwt" => &JWT,
        "hex" => &HEX,
        "b64" => &B64,
        "email" => &EMAIL,
        "user" => &USER,
        _ => unreachable!(),
    };
    slot.get_or_init(|| {
        let p = match pattern {
            "header" => r"(?i)(authorization|proxy-authorization|cookie|set-cookie|x-api-key|x-auth-token)[\t\n\f\r ]*:[\t\n\f\r ]*[^\r\n]*",
            "kv" => r#"(?i)["']?(authorization|proxy-authorization|x-api-key|x-auth-token|password|passwd|pwd|secret|token|api[_-]?key|session(?:[_-]?id)?|csrf)["']?[\t\n\f\r ]*[=:][\t\n\f\r ]*["']?[^&\t\n\f\r "',}]+"#,
            "jwt" => r"(?-u:\b)eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}(?-u:\b)",
            "hex" => r"(?-u:\b)[A-Fa-f0-9]{32,}(?-u:\b)",
            "b64" => r"(?-u:\b)[A-Za-z0-9+/]{40,}={0,2}",
            "email" => r#"(?-u:\b)([A-Za-z0-9._%+\-])[A-Za-z0-9._%+\-]*@([A-Za-z0-9.\-]+\.[A-Za-z]{2,})(?-u:\b)"#,
            "user" => r"(?i)(://)[^/@\t\n\f\r :]+:[^/@\t\n\f\r ]+@",
            _ => unreachable!(),
        };
        Regex::new(p).expect("invalid regex in port")
    })
}

/// Go `maskKeepEnds`: short values disappear entirely, long ones keep four
/// bytes on each side. The matched alphabet here is ASCII, so byte slicing is
/// safe.
fn mask_keep_ends(v: &str) -> String {
    if v.len() <= 8 {
        return "<redacted>".to_string();
    }
    let mut out = String::with_capacity(v.len() + 3);
    out.push_str(&v[..4]);
    out.push_str("***");
    out.push_str(&v[v.len() - 4..]);
    out
}

#[allow(unused_variables)]
pub fn maskIdentitySample(s: String) -> Result<String, String> {
    // Regex::replace_all returns Cow and avoids allocating when a pass finds
    // nothing, which is the common case for ordinary snippets.
    let s = re("header").replace_all(&s, "${1}: <redacted>").into_owned();
    let s = re("kv").replace_all(&s, "${1}=<redacted>").into_owned();
    let s = re("jwt").replace_all(&s, "<jwt>").into_owned();
    let s = re("hex")
        .replace_all(&s, |c: &Captures| mask_keep_ends(&c[0]))
        .into_owned();
    let s = re("b64")
        .replace_all(&s, |c: &Captures| mask_keep_ends(&c[0]))
        .into_owned();
    let s = re("email").replace_all(&s, "${1}***@${2}").into_owned();
    let s = re("user").replace_all(&s, "${1}<redacted>@").into_owned();
    Ok(s)
}
