# Interface tests

2026-12-25 15:58 EST, Chromium, four-node lab cluster. 17 of 17 passed.

| Test | Result | |
|---|---|---|
| Sign in, with a wrong password first | Passed |  |
| Create virtual addresses and records | Passed |  |
| Every page, light, 1440 px wide: no errors, no overflow, WCAG 2.2 AA | Passed | 35 views |
| Every page, dark, 1440 px wide: no errors, no overflow, WCAG 2.2 AA | Passed | 35 views |
| Every page, light, 360 px wide: no errors, no overflow, WCAG 2.2 AA | Passed | 35 views |
| Keyboard: skip link, command palette, tabs, visible focus | Passed |  |
| Records: invalid input, add, edit, delete, effective in DNS | Passed |  |
| Filtering: rules, domain test, preset warning | Passed |  |
| Live queries: stream, pause, resume, details, export | Passed |  |
| Synchronization: steps, sent and received JSON, side-by-side difference | Passed |  |
| Virtual IPs: controlled move | Passed |  |
| Diagnostics: all checks pass on all nodes, lookup, bundle | Passed |  |
| Node page: every tab, login, maintenance | Passed |  |
| Backups: create, compare | Passed |  |
| Users: viewer sees every page without change buttons, deletion ends the session | Passed |  |
| Two-step sign-in: set up, wrong code, recovery code, turn off | Passed |  |
| Offline node, unreachable manager and unknown page | Passed |  |
