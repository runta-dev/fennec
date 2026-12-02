# Fennec plan resources

Runta owns pricing and the default-off `fennec_plans_enabled` feature flag.
The plan API is unavailable while the flag is off. Fennec then keeps the
legacy default: request 2 vCPU / 4 GiB, limit 8 vCPU / 16 GiB, 100 GiB disk.

| Plan | Monthly price | CPU / memory request | CPU / memory limit | Disk | Monthly CPU / memory / disk allowance |
| --- | --- | --- | --- | --- | --- |
| Starter | USD 30 | 2 vCPU / 4 GiB | 4 vCPU / 8 GiB | 50 GiB | 6,000 vCPU-h / 12,000 GiB-h / 75,000 GiB-h |
| Pro | USD 50 | 4 vCPU / 8 GiB | 8 vCPU / 16 GiB | 100 GiB | 12,000 vCPU-h / 24,000 GiB-h / 150,000 GiB-h |

Creation reads the current plan from Runta. A cached plan cannot select a
new machine size after the server disables plans. The daemon changes an
existing machine only after a successful plan read and restarts it when idle.
Disks retain their current size if it is larger than the plan default.
The legacy resource repair path preserves the two plan shapes.

The resource allowances remain unchanged from the pricing proposal. Pro
includes twice each resource allowance for 66.7% more money. These are
resource hours, not monthly USD credits or model tokens. Runta's
`docs/fennec-plans.md` describes billing and the audited activation command.
