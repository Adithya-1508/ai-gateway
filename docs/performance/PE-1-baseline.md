# PE.1 â€” Performance Engineering Baseline

**Date:** 2026-12-06
**Branch:** `perf/pe-1-baseline`
**Base revision:** `2313b89dd1bfc8b3181a97911e4ac6ac0fe499d9` (recorded M1.5 merge)
**Status:** Partial validation â€” implementation review pending; further performance testing deferred, not abandoned.

## 1. Purpose and scope

PE.1 establishes a measurable baseline for the Go AI Gateway before introducing PostgreSQL persistence (M1.6). The approach is to measure, profile, form a hypothesis, make a narrowly scoped change, and verify correctness and performance. The initial throughput objective is 1,000 successful requests/s, with a later exploratory objective of 10,000 requests/s and a gateway-only P99 overhead objective below 5 ms. These are engineering targets, not production capacity claims.

This branch introduces two allocation optimizations, Go microbenchmarks, a local mock inference provider, a k6 workload and a Windows process CPU measurement script. Further experiments will resume after feature development progresses; this report is the checkpoint for that continuation.

## 2. Experimental environment

| Component | Recorded configuration |
|---|---|
| Machine | ASUS TUF Gaming F15 FX506LH |
| Processor | Intel Core i5-10300H, 4 physical cores / 8 logical processors |
| Memory | Approximately 7.84 GiB usable; available memory varied substantially |
| Operating system | Windows 11, native PowerShell execution |
| Go | go1.27.4, windows/amd64, GOAMD64=v1, CGO_ENABLED=0 |
| Load generator | k6 v2.4.0 |
| Gateway | `127.0.0.1:8080`, admission capacity 2 |
| Mock upstream | `127.0.0.1:11435`, zero intentional delay for HTTP baselines |
| Workload | Non-streaming POST `/v1/chat/completions`, model `llama3.2` |
| Logging | JSON structured logs; terminal, file and NUL destinations evaluated |

The gateway, load generator and mock provider share one laptop. Background applications, memory pressure, scheduling and filesystem activity were not fully controlled. The workspace resides under OneDrive. No cloud infrastructure or paid inference was used in these mock experiments. Results are local observations and not transferable capacity estimates.

## 3. Measurement methodology

- Go benchmarks use `b.Loop()` and `b.ReportAllocs()`. Allocation metrics are per benchmark operation, not resident memory or total production cost.
- The handler benchmark uses a synthetic inbound request and response recorder, with an actual loopback HTTP upstream in the same benchmark process. It is not equivalent to an end-to-end HTTP load test.
- The telemetry benchmark writes serialized JSON to `io.Discard`, isolating logging construction and serialization from terminal or disk output.
- HTTP experiments use a standalone mock provider and k6 closed-loop virtual users (VUs), with one outstanding request per VU and no intentional think time. RPS is successful requests divided by the measured run duration, including completion during graceful stop when applicable.
- Success is HTTP 200, with separate checks for a request ID and expected token usage (108 total tokens). These checks do not constitute exhaustive response validation.
- The mock returns a preconstructed response: 33 prompt tokens, 75 completion tokens, 108 total tokens. Reported token throughput is synthetic, not LLM generation performance.
- k6 HTTP duration is not gateway-only overhead. It excludes some client-side phases and does not establish internal timing precision. Percentiles from different runs are not combined.

## 4. Profiling findings

### 4.1 CPU profile

A sequential handler benchmark CPU profile recorded 30.11 CPU-seconds of samples over 22.47 seconds of elapsed time (approximately 1.34 CPU cores on average across the benchmark process).

| Function / path | Profile share |
|---|---:|
| `runtime.cgocall` (flat) | 30.26% |
| `internal/poll.(*FD).execIO` (cumulative) | 32.71% |
| `bufio.(*Writer).Flush` (cumulative) | 28.23% |
| `net.(*conn).Write` (cumulative) | 25.51% |
| `UpstreamClient.Chat` (cumulative) | 12.99% |
| `runtime.mallocgc` (flat) | 0.70% |

Windows native syscall paths contributed materially to the profile; the `cgocall` symbol alone does not imply the application enabled cgo. Cumulative entries overlap. The profile includes client, harness, mock and runtime activity; it cannot directly attribute production server wall-clock latency.

### 4.2 Allocation profile

| Allocation path | Recorded cumulative or flat allocation |
|---|---:|
| Total sampled allocation space | 1,400.49 MB |
| `bufio.NewReaderSize` (flat) | 293.12 MB |
| `http.Header.Clone` (flat) | 106.53 MB |
| `RequestTelemetry.Log` (cumulative) | 68.53 MB |
| Telemetry attribute append (flat source attribution) | 47.03 MB |
| `httptest.NewRequest` (cumulative) | 362.63 MB |
| Handler path (cumulative) | 673.19 MB |
| Upstream client path (cumulative) | 392.11 MB |

Allocation-space figures represent cumulative allocated bytes, not live heap. The benchmark harness contributes substantially. The actionable findings were telemetry slice growth and eager construction of a request-scoped error logger on successful requests.

### 4.3 Request ID generation

Secure random request IDs remain unchanged. The recorded benchmark measured 32 B/op and one allocation/op; two five-run series had median times of approximately 166.4 ns and 178.6 ns. The returned hex string accounts for a necessary allocation in the existing implementation. No unsafe pooling or weaker randomness was introduced.

## 5. Implemented optimizations

### 5.1 Telemetry attribute preallocation

File: `internal/proxy/telemetry.go`.

Allocate the attribute slice with capacity 14 and append the existing required and optional attributes. Preserve the telemetry fields and conditional emission semantics. Compiler escape analysis reported that the slice allocation does not escape in the tested implementation.

| Metric | Before | After | Change |
|---|---:|---:|---:|
| Bytes/op | 977 | 400 | âˆ’59.06% |
| Allocations/op | 12 | 11 | âˆ’8.33% |
| Median of five benchmark timings | 3,576 ns | 3,901 ns | +9.09% |
| Mean of five benchmark timings | 4,392.4 ns | 4,149.6 ns | âˆ’5.53% |

The allocation improvement was consistent across the recorded runs. Timing results were mixed; no reliable latency improvement is claimed.

### 5.2 Lazy error logging

File: `internal/proxy/handler.go`.

Remove eager `slog.Default().With(...)` construction for every request. Attach the request ID directly when logging inference or response-write errors. Preserve structured completion telemetry, existing error classification and privacy constraints.

| Handler benchmark stage | Mean bytes/op (five runs, rounded) | Allocations/op | Median ns/op |
|---|---:|---:|---:|
| Fresh baseline | 19,448 | 166 | 167,036 |
| After telemetry preallocation | 18,778 | 165 | 260,496 |
| After lazy logger | 18,432 | 157 | 384,902 |

Combined change: approximately **1,016 fewer bytes/op (5.22%)** and **9 fewer allocations/op (5.42%)**. Median timings worsened across these runs; environmental variability prevents clean causal attribution. The branch retains the changes for their measured allocation benefits, subject to code review and correctness checks, not a demonstrated latency speedup.

## 6. End-to-end HTTP baseline

All successful runs below used the zero-delay mock provider. Latencies are client-observed HTTP durations. Each row is an individual recorded run, not an aggregate of repetitions.

| Logging / experiment | VUs | Configured duration | Successful requests | Successful RPS | Mean ms | P50 ms | P95 ms | P99 ms | Max ms |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| Terminal | 1 | 15 s | 2,295 | 116.87 | 8.22 | 1.58 | 20.54 | 63.18 | 6,070 |
| Terminal | 2 | 15 s | 3,208 | 197.20 | 9.35 | 2.69 | 32.12 | 84.68 | 3,010 |
| File | 1 | 15 s | 5,650 | 368.62 | 2.09 | 0.526 | 13.49 | 37.68 | 90.68 |
| File | 2 | 15 s | 9,393 | 605.08 | 2.68 | 0.531 | 12.31 | 48.49 | 487.09 |
| NUL | 1 | 15 s | 6,549 | 436.51 | 2.08 | 0.526 | 4.08 | 30.19 | 1,270 |
| NUL | 2 | 15 s | 4,790 | 318.09 | 6.05 | 1.49 | 31.07 | 53.37 | 604.4 |
| NUL, resource investigation | 2 | 15 s | 1,853 | 115.72 | 16.31 | 5.17 | 47.20 | 123.65 | 1,830 |
| NUL, short high-throughput observation | 2 | 20 s | 77,758 | 3,887.72 | 0.399 | 0.526 | 0.596 | 1.10 | 45.15 |
| NUL, sustained validation attempt | 2 | 60 s | 15,614 | 260.13 | 6.95 | 0.811 | 30.47 | 68.52 | 1,410 |

Every row above recorded zero HTTP failures and 100% of the implemented correctness checks passing. Logging configuration and binary were intended to remain fixed for the later NUL runs; exact process provenance and resource conditions were not independently captured for every run.

### 6.1 Logging investigation

File logging improved observed two-VU throughput from 197.20 to 605.08 RPS relative to the original terminal run. NUL logging improved the single-VU observation but did not consistently improve two-VU throughput. NUL still incurs JSON serialization and OS output calls; it is not equivalent to `io.Discard` or disabling telemetry entirely.

The results support investigating terminal rendering and output backpressure, but do not isolate a causal logging speedup. Intermittent stalls occurred under all three destinations. File logging is the provisional default for subsequent observable experiments; NUL is diagnostic only.

### 6.2 Invalid experiments and recovery

Initial file-redirection runs failed due to a port-binding conflict on 8080. Subsequent failed NUL runs included an unavailable mock provider, confirmed by a connection refusal on 11435 and HTTP 502 from the gateway. A separate manual curl request initially returned HTTP 400 due to malformed JSON transmission; file-backed JSON resolved that issue. The exact reason the mock stopped was not established.

Failed runs are excluded from the performance comparison. Always verify process ownership, upstream availability, correct configuration and a passing smoke test after restarting either service. Preserve diagnostic output where practical. Do not benchmark a failing endpoint.

## 7. System resource investigation

A 25-sample Windows performance-counter capture spanning approximately 29 seconds showed:

| Metric | Recorded observation |
|---|---:|
| Peak total CPU utilization | 100% |
| Peak processor queue length | 106 |
| Available memory range | 492â€“838 MB |
| Peak pages input/sec | 15,836.65 |
| Peak average disk transfer latency | 4.65 ms |

The system exhibited substantial CPU contention and limited available memory. Page input activity includes disk-backed reads for hard faults, including mapped files; it does not establish page-file thrashing by itself. Thermal throttling was not measured. The counter capture and k6 output were not precisely timestamp-aligned, so per-request causal attribution is unavailable.

One 10-second process-level snapshot during the 60-second test recorded gateway 2.67%, k6 2.65%, and mock provider 1.68% of normalized machine CPU capacity, or 7.00% combined. In the same snapshot, the listed WebView2 process used 10.21%, listed Chrome processes 6.59%, and listed Antigravity processes 7.25%. These are incomplete process-level observations, not a full accounting of system CPU usage. They cannot isolate a particular application as the cause.

The clean-environment isolation test was intentionally deferred by the project owner. No further environment tuning is a prerequisite for closing this branch.

## 8. Performance acceptance checkpoint

The 20-second run demonstrated 3,887.72 successful RPS, 77,758 successful requests, 155,516 passing checks, and P99 HTTP latency of 1.10 ms. This is the highest observed run-average throughput, not a reproducible capacity guarantee.

The 60-second validation completed 15,614 successful requests and 31,228 passing checks. Approximately 7,685 completions (49.2%) occurred during the first three seconds, with only approximately 139.1 completions/s for the remaining 57 seconds.

| Gate | Result | Status |
|---|---|---|
| Telemetry allocation reduction | 977 â†’ 400 B/op | Demonstrated |
| Handler allocation reduction | 166 â†’ 157 allocs/op | Demonstrated |
| Repeatable latency improvement from code changes | Not established | Open |
| Initial 1,000 RPS objective in short run | 3,887.72 RPS over 20 s | Demonstrated once |
| 60-second throughput â‰¥1,000 RPS | 260.13 RPS | Not met; deferred |
| 60-second P99 HTTP latency â‰¤5 ms | 68.52 ms | Not met; deferred |
| HTTP correctness during 60-second run | 0 failures; 31,228/31,228 checks | Passed |
| Interrupted iterations during 60-second run | 0 | Passed |
| Gateway-only P99 overhead <5 ms | Not reliably measured | Open |
| 10,000 sustained RPS | Not tested | Open |

Some gateway logs reported zero durations or equal total and upstream durations for fast mock requests. Timing resolution or measurement limitations may contribute; zero observed duration does not prove zero processing cost. Completion telemetry is measured before the completion log itself, and the upstream timer covers more than provider computation. Internal overhead must be defined and measured consistently before claiming that target.

**PE.1 verdict: partial validation.** Merge eligibility is based on correctness, review and reproducible allocation improvements, not on meeting every throughput target. The performance workstream remains open.

## 9. Reproduction runbook (Windows PowerShell)

Run from repository root. Ensure ports 8080 and 11435 are not occupied by unrelated processes. Install k6 separately if unavailable.

```powershell
New-Item -ItemType Directory -Force profiles | Out-Null
go build -o profiles/mock-provider.exe ./tools/mock-provider
go build -o profiles/gateway.exe ./cmd/gateway
```

Terminal 1 â€” keep the provider running:

```powershell
.\profiles\mock-provider.exe "-delay=0ms"
```

Terminal 2 â€” keep the gateway running:

```powershell
$env:OLLAMA_URL = "http://127.0.0.1:11435"
$env:MAX_CONCURRENT_REQUESTS = "2"
cmd.exe /c "profiles\gateway.exe > profiles\gateway-file.log 2>&1"
```

Terminal 3 â€” inspect listeners and validate functionality:

```powershell
Get-NetTCPConnection -LocalPort 8080,11435 -State Listen |
    Select-Object LocalPort, OwningProcess
Get-Content profiles/gateway-file.log -Tail 5
k6 run --vus 1 --iterations 5 benchmarks/k6/gateway.js
```

Require five successful requests, ten passing checks and zero failures before proceeding. Check the summary explicitly even if k6 returns exit code zero; correctness thresholds must be confirmed in the current script. Verify the gateway log contains completion events.

```powershell
k6 run --vus 1 --duration 15s benchmarks/k6/gateway.js
k6 run --vus 2 --duration 15s benchmarks/k6/gateway.js
k6 run --vus 2 --duration 60s benchmarks/k6/gateway.js
```

For logging comparisons, restart only the gateway, keep the mock running, and repeat the preflight after each restart. Terminal logging uses `.\profiles\gateway.exe`; NUL uses `cmd.exe /c "profiles\gateway.exe > NUL 2> profiles\gateway-null-errors.log"`. Structured application errors may still be discarded because the current logger writes to stdout.

Go microbenchmarks and profiling:

```powershell
go test ./internal/proxy -run '^$' -bench '^BenchmarkGatewayHandler$' -benchmem -count=5
go test ./internal/proxy -run '^$' -bench 'Telemetry|RequestID' -benchmem -count=5
go test -c -o profiles/proxy.test.exe ./internal/proxy
.\profiles\proxy.test.exe "-test.run=^$" "-test.bench=^BenchmarkGatewayHandler$" "-test.benchtime=15s" "-test.cpuprofile=profiles/cpu.prof"
.\profiles\proxy.test.exe "-test.run=^$" "-test.bench=^BenchmarkGatewayHandler$" "-test.benchtime=15s" "-test.memprofile=profiles/memory.prof"
go tool pprof -top profiles/proxy.test.exe profiles/cpu.prof
go tool pprof -top -alloc_space profiles/proxy.test.exe profiles/memory.prof
```

For process CPU sampling, run `.\benchmarks\measure-cpu.ps1` while the workload is active. The script measures deltas over a sampling window and reports normalized machine CPU usage. Processes launched after its first snapshot are excluded. Capture timestamped resource counters concurrently in future tests and retain run configuration alongside results.

Generated logs, binaries, raw profiles and local request payloads belong in ignored `profiles/`, not source control. Retain raw measurements locally for later comparison; this report is the repository checkpoint. Reproduction commands are documented from the project workflow and have not been independently re-executed against the final staged tree.

## 10. Engineering decisions and continuation backlog

| Decision | Rationale |
|---|---|
| Retain cryptographically random request IDs | No evidence justifies weakening identifiers or unsafe pooling. |
| Retain telemetry preallocation and lazy logger | Consistent allocation reductions; latency benefit unproven. |
| Keep mock provider and benchmark tooling | Repeatable, inference-independent gateway experiments. |
| Require functional preflight | Prevent invalid measurements from unavailable services or port conflicts. |
| Avoid speculative asynchronous logging and worker pools | Existing evidence does not justify added complexity. |
| Defer environment isolation | Owner prioritizes continued feature development. |
| Resume performance testing later | Preserve evidence and backlog; do not mark unresolved gates as passed. |

### Resumption checklist

- [ ] Preserve baseline revision, binary identity, workload, logging destination and host configuration for each run.
- [ ] Repeat interleaved terminal/file/NUL comparisons and collect process/system counters aligned with request timing.
- [ ] Evaluate clean-environment or dedicated-host results if appropriate; avoid disabling security services.
- [ ] Revisit timing precision and measure gateway-only overhead using a documented boundary.
- [ ] Test admission saturation with a controlled upstream delay (e.g. 100 ms), paced arrival rates and separate successful, expected HTTP 503 and unexpected-failure metrics; verify `Retry-After` and recovery.
- [ ] Investigate HTTP connection reuse and pool behavior under controlled conditions before tuning.
- [ ] Repeat sustained 1,000 RPS tests, then explore higher concurrency and the 10,000 RPS target only when evidence supports it.
- [ ] Measure PostgreSQL persistence overhead separately in PE.2, comparing against a matched pre-persistence workload.
- [ ] Measure streaming and backpressure in a later dedicated performance milestone.
- [ ] Update this report or add follow-up reports with raw evidence references and explicit acceptance verdicts.

## 11. Branch closure and next milestone

Earlier targeted tests passed after each optimization, and a full `go test ./...` run passed after the lazy logger change. These are historical observations, not verification of the final staged branch. Before merging, review all staged changes, run formatting checks, vet, build, unit/integration tests and the repository CI/race checks; resolve review findings. Avoid staging unrelated working-tree changes or generated artifacts.

Proceed to M1.6 PostgreSQL persistence from updated `main` after the performance PR is reviewed and merged. Keep the remaining performance objectives in the backlog; feature development and subsequent performance work are complementary, not mutually exclusive.
