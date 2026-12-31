# Mobile workspace UX

Verified 2026-11-16 from mobile source and Flutter tests; upstream review on 2026-11-15.

## Entry choices

The connection screen offers **AI and bots** or **ERP and AI**. The choice is
saved with the connection and can be changed later. Existing connections retain
the ERP layout. AI opens chat first, replaces the ERP navigation label with an
account entry, and hides business shortcuts on the connection screen.

This client choice is a navigation preference on `full` servers, while servers configured with `surfaceMode: "harness"` (`obserp-cli configure-surface harness`) enforce standalone AI harness mode from server authority: `/api/mobile/status`, `/api/health` and `/api/assistant/agent` report `surfaceMode: "harness"` (`erpEnabled: false`), mobile ERP endpoints (`/api/mobile/dashboard`, `/api/mobile/approvals`, `/api/mobile/expenses`) return `404` (`erp_surface_disabled`), and the mobile app locks the workspace to **AI and bots** with a clear harness status chip. Both modes still require the private Tailscale server, normal account sign-in and MFA, and pairing tokens authorize connection status only. Delegated specialist turns (`delegate_subagent`) execute at bounded depth `1` under `specialist ∩ caller ∩ readOnly` permissions and render expandable multi-agent task cards on web and mobile.

## Interaction changes

- Keep agent identity readable on phone widths; omit the duplicate brand badge.
- Keep compact chat controls inside padded touch targets.
- Announce the speaker for modern message bubbles.
- Stack receipt actions on phones and with large text, with wrapping labels.
- Preserve Obserp branding; other products supply concepts only.

## Open-source references

Reviewed 2026-11-15. No new UI dependency was added.

| Upstream | License and fit | Use |
| --- | --- | --- |
| [Flyer Chat](https://github.com/flyerhq/flutter_chat_ui) | UI [Apache-2.0](https://github.com/flyerhq/flutter_chat_ui/blob/main/packages/flutter_chat_ui/LICENSE); core MIT. Backend-agnostic Flutter chat. | Consider if replacing the current chat stack; adding it now would duplicate message state and custom tool cards. |
| [assistant-ui](https://github.com/assistant-ui/assistant-ui) | [MIT](https://github.com/assistant-ui/assistant-ui/blob/main/LICENSE); React/TypeScript, not a Flutter dependency. | Borrow [multi-agent task cards and expandable transcripts](https://www.assistant-ui.com/docs/tools/multi-agent) when delegated execution exists. |
| [Flutter AI Toolkit](https://github.com/flutter/ai) | [BSD-3-Clause](https://github.com/flutter/ai/blob/main/LICENSE); supplies composer and attachment patterns, but adds provider/recording dependencies. | Reference its layout while retaining the current private server transport. |

Prefer the existing Flutter widgets and markdown renderer for the current change.
Any future package migration needs a fresh manifest/license review and transport,
accessibility, cancellation, attachment and authorization checks.
