# Agy DB Independent Binary Protobuf Fixtures

These sanitized raw Protobuf `.bin` fixtures are independently constructed per the wire-format specification aligned with `ifelseboyxx/agy-hud@399a32189b0e0f57a9f0c22b83bf5bae2833c31a` and Antigravity CLI `v1.5.15–v1.5.30+` (generated independently of the Go decoder to avoid circular encoder/decoder tests):

- `gen_orchestrator_planner.bin`: `modelEnum=1667`, `PlannerConfig(1667, 1669)`, `ctxMax=512_000`, `ctxUsed=120_000`, `think=200`, `out=600`, `ttft=0.5s`, `stream=2.0s` (`300 tok/s`), `TokenBreakdown` with `System=15k`, `Tools=30k` (`mcp_github=12k` + `read_file=18k` -> `Tools=18k`, `MCP=12k`), `Messages=75k` (`FixedOverhead=45k`), packed `step_indices=[3,4]`.
- `gen_orchestrator_executor.bin`: `modelEnum=1669`, `PlannerConfig(1667, 1669)`, `ctxMax=480_000`, `ctxUsed=200_000`, `Usage(in=150k, cr=50k, cw=25k => providerInput=225_000, out=900, think=300)`, `ttft=0.8s` (`800ms`), `stream=3.0s` (`300 tok/s`), `step_indices=[8]`.
- `gen_burst.bin`: `isBurst` (`ttft=3.0s > stream=0.2s`, `out=400` -> `effSec=3.2s` -> `125 tok/s`).
- `gen_tail_flush.bin`: `isTailFlush` (`ttft=10.0s`, `stream=0.5s`, `out=1050` -> `effSec=10.5s` -> `100 tok/s`).
- `gen_retry_quarantined.bin`: `RetryInfo` with two non-zero output attempts (`150`, `250`) and error plaintext marker -> `quarantinedRate=true`, `effSec=4.0s` (`100 tok/s`), excluded from `SessionAvgTokSec`, zero error plaintext persisted.
- `gen_canceled.bin`: `generationError` containing `"canceled"` + `think=9999` + `out=9999` -> excluded from `CurrentTokSec`, `TTFT`, `SessionAvgTokSec`, and `CumulativeReasoning`.
- `gen_ttft_only.bin`: `out=0`, `ttft=0.9s` (`900ms`) -> `HasMeasuredThroughput=false`, `HasMeasuredTTFT=true`, `MeasuredTTFTMs=900`.
- `step_checkpoint_9000b.bin`: `CHECKPOINT` (`step_type=23`) with `30.5`=6000B (contains synthetic secret marker never persisted), `30.30.1`=2000B, `30.31.1`=1000B (total 9000B -> `SummaryEstimate=3000`).
