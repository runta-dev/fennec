## Baseline, five sessions and combined optimization

Memory is MiB; each cell is RSS / PSS. Individual conditions are three-trial medians; the five-session cohort is a mean.

| Agent | Version | Cold start, s | Untouched 30s RSS/PSS | Untouched 300s RSS/PSS | Replied 30s RSS/PSS | Replied 300s RSS/PSS | Five sessions, replied 300s mean RSS/PSS | Optimized replied 300s RSS/PSS |
|---|---|---:|---:|---:|---:|---:|---:|---:|
| claude | 2.1.332 | 0.287 | 229.5 / 227.1 | 219.0 / 216.6 | 245.4 / 242.9 | 237.2 / 234.7 | 238.6 / 155.6 | 214.5 / 212.2 |
| codex | 0.172.0 | 0.643 | 318.6 / 255.0 | 298.4 / 230.0 | 336.5 / 270.7 | 329.7 / 271.0 | 326.8 / 126.2 | 215.3 / 123.6 |
| pi | 1.6.1 | 0.318 | 104.1 / 100.6 | 101.9 / 98.5 | 113.2 / 109.8 | 113.2 / 109.8 | 113.3 / 73.9 | 111.0 / 108.0 |
| agy | 1.5.24 | 0.164 | 248.9 / 182.3 | 252.3 / 185.9 | 294.3 / 227.4 | 264.0 / 197.1 | 263.9 / 149.5 | 258.1 / 190.3 |

| Agent | Process role | Replied 300s RSS/PSS, median MiB | Present trials |
|---|---|---:|---:|
| claude | frontend | 237.2 / 234.7 | 3/3 |
| codex | app-server | 197.9 / 197.8 | 3/3 |
| codex | frontend | 130.9 / 72.2 | 3/3 |
| pi | frontend | 113.2 / 109.8 | 3/3 |
| agy | frontend | 264.0 / 197.1 | 3/3 |

## Independent conditions and timing

Memory is RSS / PSS in MiB at 300 seconds. Time is median seconds; n excludes unrecorded values. Lite/jitless rows are untouched startup only: requests fail.

| Condition | Idle RSS/PSS | Input-ready wall | Startup CPU | Reply wall | Reply CPU |
|---|---:|---:|---:|---:|---:|
| agy/base | 264.0 / 197.1 | 0.164 (n=3) | 0.220 (n=1) | 3.111 (n=2) | 0.130 (n=1) |
| agy/control | 264.5 / 197.1 | 0.143 (n=3) | 0.230 (n=3) | 4.248 (n=3) | 0.180 (n=3) |
| agy/lever/headless | 244.8 / 159.8 | 2.141 (n=3) | 0.180 (n=3) | 3.005 (n=3) | 0.060 (n=3) |
| agy/lever/malloc | 261.2 / 171.2 | 0.155 (n=3) | 0.220 (n=3) | 4.064 (n=3) | 0.190 (n=3) |
| agy/lever/multiplex | 244.2 / 159.3 | 2.182 (n=3) | 0.190 (n=3) | 3.003 (n=3) | 0.040 (n=3) |
| agy/lever/nonessential | 241.4 / 178.1 | 2.003 (n=3) | 0.190 (n=3) | 2.861 (n=3) | 0.030 (n=3) |
| agy/lever/reclaim64 | 262.9 / 193.9 | 0.173 (n=3) | 0.230 (n=3) | 4.984 (n=3) | 0.190 (n=3) |
| agy/opt | 258.1 / 190.3 | 0.155 (n=3) | 0.270 (n=3) | 5.353 (n=3) | 0.260 (n=3) |
| claude/base | 237.2 / 234.7 | 0.287 (n=3) | 0.380 (n=1) | 4.021 (n=2) | 0.340 (n=1) |
| claude/control | 247.0 / 244.5 | 0.245 (n=3) | 0.310 (n=3) | 3.755 (n=3) | 0.560 (n=3) |
| claude/lever/headless | 191.2 / 188.8 | 0.172 (n=3) | 0.210 (n=3) | 2.867 (n=3) | 0.230 (n=3) |
| claude/lever/headless-bare | 166.9 / 164.5 | 0.143 (n=3) | 0.160 (n=3) | 2.596 (n=3) | 0.160 (n=3) |
| claude/lever/malloc | 241.7 / 239.2 | 0.245 (n=3) | 0.310 (n=3) | 3.515 (n=3) | 0.570 (n=3) |
| claude/lever/nonessential | 218.2 / 215.9 | 0.234 (n=3) | 0.280 (n=3) | 2.891 (n=3) | 0.470 (n=3) |
| claude/lever/reclaim64 | 240.2 / 237.8 | 0.276 (n=3) | 0.330 (n=3) | 3.922 (n=3) | 0.570 (n=3) |
| claude/lever/smol-attempt | 242.8 / 240.3 | 0.245 (n=3) | 0.300 (n=3) | 3.878 (n=3) | 0.570 (n=3) |
| claude/opt | 214.5 / 212.2 | 0.225 (n=3) | 0.280 (n=3) | 2.716 (n=3) | 0.430 (n=3) |
| codex/base | 329.7 / 271.0 | 0.643 (n=3) | 0.310 (n=1) | 3.200 (n=2) | 0.150 (n=1) |
| codex/control | 330.4 / 273.3 | 0.633 (n=3) | 0.280 (n=3) | 4.097 (n=3) | 0.280 (n=3) |
| codex/lever/daemonoff | 227.9 / 135.2 | 0.360 (n=3) | 0.150 (n=3) | 3.938 (n=3) | 0.270 (n=3) |
| codex/lever/headless | 163.6 / 91.4 | 0.103 (n=3) | 0.080 (n=3) | 3.439 (n=3) | 0.040 (n=3) |
| codex/lever/malloc | 331.9 / 273.5 | 0.592 (n=3) | 0.260 (n=3) | 3.175 (n=3) | 0.280 (n=3) |
| codex/lever/multiplex | 164.0 / 91.8 | 0.137 (n=3) | 0.090 (n=3) | 3.936 (n=3) | 0.040 (n=3) |
| codex/lever/nonessential | 309.7 / 252.5 | 0.531 (n=3) | 0.240 (n=3) | 3.634 (n=3) | 0.150 (n=3) |
| codex/lever/reclaim64 | 324.2 / 324.0 | 0.662 (n=3) | 0.250 (n=3) | 4.997 (n=3) | 0.170 (n=3) |
| codex/opt | 215.3 / 123.6 | 0.378 (n=3) | 0.140 (n=3) | 2.743 (n=3) | 0.130 (n=3) |
| pi/base | 113.2 / 109.8 | 0.318 (n=3) | 0.310 (n=1) | 1.894 (n=2) | 0.100 (n=1) |
| pi/control | 111.9 / 108.3 | 0.297 (n=3) | 0.270 (n=3) | 3.544 (n=3) | 0.160 (n=3) |
| pi/lever/headless | 92.0 / 89.0 | 0.164 (n=3) | 0.220 (n=3) | 2.193 (n=3) | 0.040 (n=3) |
| pi/lever/jitless | 87.4 / 84.1 | 0.305 (n=3) | 0.240 (n=3) | not recorded | not recorded |
| pi/lever/lite | 84.9 / 81.7 | 0.318 (n=3) | 0.250 (n=3) | not recorded | not recorded |
| pi/lever/malloc | 104.3 / 101.0 | 0.285 (n=3) | 0.260 (n=3) | 2.091 (n=3) | 0.160 (n=3) |
| pi/lever/nonessential | 110.6 / 107.5 | 0.285 (n=3) | 0.270 (n=3) | 2.012 (n=3) | 0.110 (n=3) |
| pi/lever/reclaim64 | 108.8 / 105.2 | 0.306 (n=3) | 0.260 (n=3) | 2.115 (n=3) | 0.150 (n=3) |
| pi/lever/sdk-multiplex | 121.5 / 118.0 | 0.439 (n=3) | 0.670 (n=3) | 2.528 (n=3) | 0.110 (n=3) |
| pi/lever/v8heap | 113.4 / 110.2 | 0.286 (n=3) | 0.280 (n=3) | 2.147 (n=3) | 0.180 (n=3) |
| pi/opt | 111.0 / 108.0 | 0.295 (n=3) | 0.300 (n=3) | 2.004 (n=3) | 0.140 (n=3) |

## Reclaim and wake

| Agent | First reply, 300s RSS/PSS | Reclaimed RSS/PSS | Swapped MiB | Reclaim wall s | Awake reply wall s | Wake reply wall s | Awake CPU s | Wake CPU s | Wake major faults |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| agy | 262.9 / 193.9 | 197.1 / 107.3 | 70.2 | 0.026 (n=3) | 3.411 (n=3) | 4.570 (n=3) | 0.110 (n=3) | 0.170 (n=3) | 3911 |
| claude | 240.2 / 237.8 | 167.3 / 164.9 | 78.4 | 0.142 (n=3) | 2.165 (n=3) | 2.331 (n=3) | 0.220 (n=3) | 0.370 (n=3) | 11546 |
| codex | 324.2 / 324.0 | 260.4 / 260.4 | 63.3 | 0.033 (n=3) | 4.935 (n=3) | 4.973 (n=3) | 0.090 (n=3) | 0.110 (n=3) | 2034 |
| pi | 108.8 / 105.2 | 55.1 / 51.7 | 54.6 | 0.053 (n=3) | 2.241 (n=3) | 2.436 (n=3) | 0.040 (n=3) | 0.060 (n=3) | 2673 |

Paired wake delta is the median of each trial's wake-minus-awake reply time, not a difference of medians. These are complete model replies, not pure page-in latency.

| Agent | Paired wake delta, s | Delta range, s | Immediately after wake RSS/PSS |
|---|---:|---:|---:|
| agy | -0.207 | -6.303 to +1.159 | 250.0 / 160.5 |
| claude | +0.161 | +0.131 to +0.166 | 241.6 / 239.1 |
| codex | +0.157 | -5.152 to +1.063 | 279.9 / 279.8 |
| pi | -0.458 | -1.369 to +0.421 | 71.9 / 68.3 |

## Multiple logical sessions in one process

| Agent | One session RSS/PSS | Five sessions total RSS/PSS | Extra session RSS/PSS, paired (five minus one)/4 | First session resumed, reply s |
|---|---:|---:|---:|---:|
| agy | 244.2 / 159.3 | 255.3 / 170.2 | 2.8 / 2.7 | 4.640 (n=3) |
| codex | 164.0 / 91.8 | 182.2 / 109.8 | 4.6 / 4.5 | 3.747 (n=3) |
| pi SDK (Node REPL fixture) | 121.5 / 118.0 | 134.3 / 130.6 | 3.5 / 3.5 | 3.199 (n=3) |

## Claude mapping categories

Each cell is median RSS / PSS MiB with its available sample count. Anonymous data is not a JS-heap measurement; anonymous executable mappings do not separate JIT and wasm.

| Mapping category | TUI baseline | Matched TUI control | Headless | Combined TUI optimization | Headless/bare |
|---|---:|---:|---:|---:|---:|
| anonymous_data_JS_native_or_wasm | 132.3 / 132.3 (n=1) | 140.7 / 140.7 (n=3) | 105.6 / 105.6 (n=3) | 120.5 / 120.5 (n=3) | 88.3 / 88.3 (n=3) |
| anonymous_executable_JIT_or_wasm | 2.4 / 2.4 (n=1) | 2.5 / 2.5 (n=3) | 1.1 / 1.1 (n=3) | 1.5 / 1.5 (n=3) | 0.5 / 0.5 (n=3) |
| executable_code | 28.6 / 28.5 (n=1) | 28.2 / 28.2 (n=3) | 25.4 / 25.4 (n=3) | 26.3 / 26.3 (n=3) | 23.5 / 23.5 (n=3) |
| executable_data | 61.7 / 61.7 (n=1) | 73.0 / 73.0 (n=3) | 56.5 / 56.5 (n=3) | 63.4 / 63.4 (n=3) | 52.0 / 52.0 (n=3) |
| other_mappings | 0.0 / 0.0 (n=1) | 0.0 / 0.0 (n=3) | 0.0 / 0.0 (n=3) | 0.0 / 0.0 (n=3) | 0.0 / 0.0 (n=3) |
| shared_libraries | 2.5 / 0.1 (n=1) | 2.6 / 0.1 (n=3) | 2.6 / 0.1 (n=3) | 2.4 / 0.1 (n=3) | 2.5 / 0.1 (n=3) |
| stack | 0.1 / 0.1 (n=1) | 0.1 / 0.1 (n=3) | 0.1 / 0.1 (n=3) | 0.1 / 0.1 (n=3) | 0.1 / 0.1 (n=3) |

## Combined Claude headless/bare with five processes

One cohort, five independent replied sessions, all alive through the 300-second samples. This combines headless, bare/nonessential controls and executable-page sharing; it is not an independent lever estimate.

Mean per-session RSS / PSS: **159.7 / 111.1 MiB**.

## Thirty seconds to five minutes

Paired changes in baseline trials, MiB. A positive change means growth; three short trials do not establish a leak. Ranges preserve outliers hidden by medians.

| Agent | Phase | Median RSS/PSS change | RSS change range | PSS change range |
|---|---|---:|---:|---:|
| claude | untouched | -10.5 / -10.6 | -41.9 to -9.2 | -41.8 to -9.2 |
| claude | after_reply | -3.2 / -3.2 | -8.2 to +37.1 | -8.2 to +37.1 |
| codex | untouched | -24.4 / -24.6 | -29.3 to -18.3 | -27.9 to -18.7 |
| codex | after_reply | -6.7 / -6.3 | -6.8 to -6.3 | -7.0 to +6.8 |
| pi | untouched | -2.1 / -2.1 | -7.6 to +0.0 | -7.2 to -0.1 |
| pi | after_reply | +0.0 / +0.0 | +0.0 to +0.0 | -0.2 to +0.0 |
| agy | untouched | +3.1 / +0.2 | -1.9 to +3.5 | -61.4 to +24.3 |
| agy | after_reply | -33.0 / -29.5 | -33.2 to -29.4 | -33.3 to +30.3 |

## Matched TUI control variation

Three immediate-prompt trials, five-minute replied idle, MiB.

| Agent | Median RSS/PSS | RSS range | PSS range |
|---|---:|---:|---:|
| claude | 247.0 / 244.5 | 239.4 to 266.7 | 237.0 to 264.3 |
| codex | 330.4 / 273.3 | 324.3 to 330.8 | 267.3 to 273.8 |
| pi | 111.9 / 108.3 | 111.5 to 115.9 | 107.9 to 112.5 |
| agy | 264.5 / 197.1 | 262.4 to 265.1 | 172.6 to 197.4 |
