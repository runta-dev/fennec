# FEN-1149: Prompt for a Runta saving plan after the free credit runs out (design)

Design only. No product code changes. Images in this folder, one per screen:

| File | Screen |
| --- | --- |
| 0-overview.png | When the prompts appear and where |
| 1-desktop-low.png | Desktop channel, balance ≤ $10 |
| 2-desktop-out.png | Desktop channel, balance used up, cloud computer stopped |
| 3-desktop-plans.png | Starter / Pro comparison |
| 4-states.png | Neighbouring states and their priority |
| 5-menubar.png | Menubar and macOS notifications |
| 6-ios.png | iOS (neutral wording only, App Store 3.1.1) |

Regenerate: `python3 -I build.py OUT && ./shoot.sh OUT` (needs google-chrome and Pillow).
