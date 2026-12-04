# Port `traffic.maskIdentitySample` to Rust

You're in a Rust crate fast-anything generated for this: `C:\tmp\rvs\ruoyi-vs\.fast\ports\traffic.maskIdentitySample`.
Write `maskIdentitySample` in `src/port.rs` so it behaves **exactly** like the Go below, and runs fast.
`src/lib.rs` is generated glue (JSON in, JSON out through a C entry point): don't edit it.
Only edit files in this folder. Don't touch the Go project.

## The original (traffic/idscan_redact.go:141)

```go
func maskIdentitySample(s string) string {
	s = identityHeaderRe.ReplaceAllString(s, `${1}: <redacted>`)
	s = identityKVRe.ReplaceAllString(s, `${1}=<redacted>`)
	s = identityJWTRe.ReplaceAllString(s, `<jwt>`)
	s = identityHexRe.ReplaceAllStringFunc(s, maskKeepEnds)
	s = identityB64Re.ReplaceAllStringFunc(s, maskKeepEnds)
	s = identityEmailRe.ReplaceAllString(s, `${1}***@${2}`)
	s = identityUserRe.ReplaceAllString(s, `${1}<redacted>@`)
	return s
}
```

## Real calls

fast-anything recorded 400 real calls (out of 60,018 while the app ran). Arguments arrive as JSON. A few:

```
maskIdentitySample("456789 header api_contract echo <B-script-probe> foxtrot delta api_contract brav")  ->  "456789 header api_contract echo <B-script-probe> foxtrot d…
maskIdentitySample("123456789 traffic_search buffer <B-script-probe> delta metrics socket probe.sh 0")  ->  "123456789 traffic_search buffer <B-script-probe> delta met…
maskIdentitySample("ot pipeline hotel request token <A-brand-ruoyi> bravo hotel abcdefghij buffer p")  ->  "ot pipeline hotel request token <A-brand-ruoyi> bravo hote…
maskIdentitySample("uffer api_contract delta digest <A-brand-ruoyi> juliet payload pipeline foxtrot")  ->  "uffer api_contract delta digest <A-brand-ruoyi> juliet pay…
maskIdentitySample("89 abcdefghij WORKER abcdefghij <A-brand-ruoyi> echo kernel probe.sh bravo requ")  ->  "89 abcdefghij WORKER abcdefghij <A-brand-ruoyi> echo kerne…
maskIdentitySample("echo RUOYI 0123456789 echo request foxtrot pipeline socket api_contract 0123456789 pipeli…  ->  "echo RUOYI 0123456789 echo request foxtrot pipeline socket…
maskIdentitySample("rnel response abcdefghij kernel <A-brand-ruoyi> kernel delta traffic_search jul")  ->  "rnel response abcdefghij kernel <A-brand-ruoyi> kernel del…
maskIdentitySample("digest api_contract DISPATCH buffer RUOYI kernel buffer socket juliet header render foxtr…  ->  "digest api_contract DISPATCH buffer RUOYI kernel buffer so…
```

100 more recorded calls are held out: verify checks them too and reports a mismatch there without the values.

## Rules

- Same result for every input, edge cases included: empty input, zero, negatives, non-ASCII text, very long input. verify tests these too.
- Floats must match within 1e-9 of their size (or of the largest value in the same array), and zeros keep their sign: -0.0 is not 0.0. Keep the same order of float operations.
- `.sum()` of an empty float iterator is -0.0 in Rust: start float sums with `fold(0.0, |a, x| a + x)`.
- Go `int` is `i64` and wraps on overflow: use `wrapping_*` where the original can overflow.
- Go strings are UTF-8 bytes: `len(s)` and `s[i]` are bytes, `for _, r := range s` and `[]rune(s)` are characters. Do the same in Rust.
- A nil slice or map arrives (and may be returned) as an empty Vec or HashMap: fast-anything treats them as equal.
- Map iteration order is random in Go: return results in the order the original does when it's deterministic.
- A function returning (T, error): return `Err(message)` where it returns a non-nil error (its message is `err.Error()`); enabled, Go gets `errors.New(message)` back, so callers comparing against sentinel errors (`err == io.EOF`, `errors.Is`) won't match.
- Return `Err(message)` where the original would fail.
- Make it fast: no needless allocation, borrow, `with_capacity`, fast paths for common cases. Threads are fine if the result is the same.
- Keep the function name.

## Check

Run `cargo check` here. Then fast-anything builds the crate in release mode and replays all recorded calls against it
(`fast-anything verify traffic.maskIdentitySample`).
