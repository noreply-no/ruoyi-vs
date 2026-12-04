# Port `traffic.identityFind` to Rust

You're in a Rust crate fast-anything generated for this: `C:\tmp\rvs\ruoyi-vs\.fast\ports\traffic.identityFind`.
Write `identityFind` in `src/port.rs` so it behaves **exactly** like the Go below, and runs fast.
`src/lib.rs` is generated glue (JSON in, JSON out through a C entry point): don't edit it.
Only edit files in this folder. Don't touch the Go project.

## The original (traffic/idscan_match.go:23)

```go
func identityFind(hay, pat []byte, boundary bool) int {
	if len(pat) == 0 || len(pat) > len(hay) {
		return -1
	}
	pos := 0
	for pos <= len(hay)-len(pat) {
		i := bytes.Index(hay[pos:], pat)
		if i < 0 {
			return -1
		}
		start := pos + i
		end := start + len(pat)
		if !boundary || identityBoundaryOK(hay, start, end) {
			return start
		}
		pos = start + 1
	}
	return -1
}
```

## Helpers it calls

Port these as private Rust functions in src/port.rs (they stay in Go for everyone else).

```go
func identityBoundaryOK(hay []byte, start, end int) bool {
	if start > 0 && isIdentityWordByte(hay[start-1]) {
		return false
	}
	if end < len(hay) && isIdentityWordByte(hay[end]) {
		return false
	}
	return true
}
```

## Real calls

fast-anything recorded 400 real calls (out of 9,900,000 while the app ran). Arguments arrive as JSON. A few:

```
identityFind([109,101,116,114,105,99,115,32,102,111,120,116,114,111,116,32,98,114,97,118,111,32,100,101,108,1…  ->  -1
identityFind([104,116,116,112,115,58,47,47,97,112,105,46,101,120,97,109,112,108,101,46,116,101,115,116,47,97,…  ->  -1
identityFind([114,101,110,100,101,114,32,114,117,111,121,105,32,114,101,110,100,101,114,32,102,111,120,116,11…  ->  -1
identityFind([47,97,112,105,47,118,49,47,105,116,101,109,115,47,58,105,100], [97,105,111,104,116,116,112,47],…  ->  -1
identityFind([120,121,122,113,114,115,116,117,118,32,104,111,116,101,108,32,100,105,115,112,97,116,99,104,32,…  ->  -1
identityFind([104,101,97,100,101,114,32,101,99,104,111,32,107,101,114,110,101,108,32,116,114,97,102,102,105,9…  ->  -1
identityFind([104,116,116,112,115,58,47,47,99,108,105,46,101,120,97,109,112,108,101,46,99,111,109,47,97,112,1…  ->  -1
identityFind([47,97,112,105,47,118,49,47,105,116,101,109,115,47,58,105,100], [112,121,116,104,111,110,45,117,…  ->  -1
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
(`fast-anything verify traffic.identityFind`).
