# Windows installation and startup verification

Issue #694 tracks a reported Windows installation failure and installed-release browser QA failures.

## Evidence and correction

The published 1.5.7 installer installed silently and its shipped CLI answered health on Windows in [run 43380435097](https://github.com/Boom-Vitt/obserp/actions/runs/43380435097). Linux and macOS also passed health before browser setup failed. This does not establish that installation works on the reported PC.

The application rejected PostgreSQL profile paths containing spaces. A default profile inherits the OS user's home path, so a Windows account name containing spaces could prevent startup after installation. Version 1.5.8 allows spaces, quotes the absolute HBA path passed through `pg_ctl`, and rejects shell expansion characters. It retains private directory ownership, SCRAM authentication and loopback listeners. No profile is moved or reset.

The native bundle tests use a spaced profile for fresh initialization and upgrade. They retain authenticated access checks, rejection of unauthenticated access, data preservation, restart and shutdown checks. PostgreSQL's [file location rules](https://www.postgresql.org/docs/16/runtime-config-file-locations.html) explain why the HBA path remains absolute.

Browser setup also sampled a transient client-side `/dashboard` URL before the server redirected a new account to MFA enrollment. It could skip enrollment and later time out looking for the workspace sign-out button. QA now waits for the rendered enrollment or workspace controls before selecting the flow. A Chromium regression test reproduces the intermediate URL without a live ERP or credentials. The general-workspace fixture verifies that the clinic is absent from navigation and returns 403, since the owner role alone does not grant clinical access. Other released navigation routes must render successfully.

## Automated Windows check

The Windows installed app QA workflow (`windows-installed-qa.yml`) was removed on 2026-11-24 when CI became macOS-only; this section describes what it checked. It built unsigned setup.exe from the same commit as the three portable bundles. It checks silent installation into the default directory, the visible NSIS directory and installation pages, replacement of synthetic old executable and shortcut files, and preservation of unrelated files. It then requires the shipped CLI and desktop window to answer `/api/health` using a spaced private profile. Closing the desktop must stop PostgreSQL. Uninstallation must retain the profile.

The default application folder remains `%LOCALAPPDATA%\BoomBigNose` for upgrade compatibility. The Start menu shortcut is named `obserp`. An absent `%LOCALAPPDATA%\obserp` folder is not evidence of an installation failure.

Diagnostics contain installer exit codes, signature status, relative installed-file names and fixed-category log summaries. Raw service logs and private profiles are not uploaded. Unexpected wizard pages fail the check. The test does not dismiss or bypass Windows security prompts.

## Owner PC check

The owner's existing Windows installation, security policy and physical UI need a separate owner check. Record whether failure occurs before the installer opens, during file extraction, or after launching the application. Record Windows version, installer version and the exact public error text. Review security protection history without disabling protection or posting private logs. Do not stop another installation or change real data as part of automated QA.

Publishing 1.5.8 remains a separate release action. A green PR proves the tested source and CI artifacts, not a published 1.5.8 installer or acceptance on the owner's PC.
