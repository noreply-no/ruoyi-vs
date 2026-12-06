# ⚡ ruoyi-vs: 1.7× faster

Measured 2026-12-04 on Intel64 Family 6 Model 186 Stepping 3, GenuineIntel (12 logical CPUs), Windows x86_64.

`go run ./cmd/pojun-maint idscan --db C:/tmp/rvs/fast-workload/index.sqlite --tiers A,B,C` went from **6.62s** to **4.01s** (median of 5 rounds, each running the original twice and Rust once in rotated order; middle half of the rounds 1.6–1.7×).

- CPU time 1.6×: **6.95s** → **4.33s** (user + system, the app and the processes it waits for)
- A/A control, the original against itself in the same rounds: -0.6% (middle half -1.2% to -0.2%); the Rust ports' change is clearly beyond that

![fast-anything report](report.svg)

| function | per call | checked against |
|---|---|---|
| `traffic.maskIdentitySample` | **22×** (52.8µs → 2.3µs) | 784/784 replay cases, 500 recorded real calls |

## How the ports were chosen

The last scan profiled `go run ./cmd/pojun-maint idscan --db C:/tmp/rvs/fast-workload/index.sqlite --tiers A,B,C`, which took **6.69s** under the profiler against **6.62s** without it (the original's median above): profiling made it run 1.0× as long. Shares are of that profiled run (`total` includes callees; `self` is the function's own body). They are not direct ratios: the profiler slows some code more than the rest, so a share isn't the part of the original's time a port can save.

| # | function | total | self | calls | outcome |
|---|---|---|---|---|---|
| 1 | `traffic.maskIdentitySample` | 45.7% | 0.0% | - | ported and enabled |
| 2 | `traffic.identityFind` | 37.0% | 0.0% | - | ported and verified, not enabled |
| 3 | `traffic.foldASCII` | 1.3% | 0.0% | - | too small to matter (1.3% of the run, 2% needed) |
| 4 | `traffic.identityTruncateAround` | 0.7% | 0.0% | - | too small to matter (0.7% of the run, 2% needed) |
| 5 | `main.main` | 93.5% | 0.0% | - | the entry point |
| 6 | `main.main` | 93.5% | 0.0% | - | the entry point |
| 7 | `main.runIDScan` | 93.5% | 0.0% | - | returns nothing |
| 8 | `main.main` | 93.5% | 0.0% | - | the entry point |

37 more functions from the scan ranked lower.

The original code stays in place: set `FAST_ANYTHING_DISABLE=1` to run it, or `fast-anything disable <id>` to remove the switch.

<sub>Made with [fast-anything](https://github.com/EL4CTEO/fast-anything)</sub>
