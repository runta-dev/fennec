# FEN-1149: Prompt for a Runta saving plan after the free credit runs out (design)

Design only. No product code changes. Each screen exists in Chinese (`zh/`) and English (`en/`).

| File | Screen |
| --- | --- |
| 0-overview | When the prompts appear and where |
| 1-desktop-low | Desktop channel, balance ≤ $10 |
| 2-desktop-out | Desktop channel, balance used up, cloud computer stopped |
| 3-desktop-plans | Desktop Starter / Pro comparison |
| 4-states | Neighbouring states and their priority |
| 5-menubar | Menubar notices and macOS notifications |
| 6-ios | iOS (neutral wording only, App Store 3.1.1) |
| 7-menubar-account | Menubar Account page with the plan card (entry point) |
| 8-menubar-plans | Menubar plan picker and card-on-file confirmation |
| 9-menubar-payment | Waiting view and the Stripe Checkout window Fennec opens |
| 10-menubar-success | Subscribed view and notification |
| 11-menubar-failures | Cancelled and failed payments |

Regenerate: `python3 -I build.py OUT/zh zh && python3 -I build.py OUT/en en && ./shoot.sh OUT/zh && ./shoot.sh OUT/en` (needs google-chrome and Pillow).
