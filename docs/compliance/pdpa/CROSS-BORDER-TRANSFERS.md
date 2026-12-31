# Cross-border transfers

> **TEMPLATE / DRAFT — not legal advice.** Must be reviewed by a qualified Thai lawyer before use. obserp holds no PDPA certification (none exists) and this does not make any deployment compliant.

## Rule

When a controller sends or transfers personal data to a foreign country or international organisation, the destination must have an **adequate** data protection standard under rules set by the Committee (PDPA section 28), unless an exception applies:

1. compliance with a law;
2. consent of the data subject, after being told the destination's protection may be inadequate;
3. necessary for a contract with the data subject, or steps at their request before a contract;
4. a contract between the controller and another person for the benefit of the data subject;
5. preventing danger to life, body or health when the data subject cannot consent;
6. substantial public interest.

Section 29 allows transfers within an affiliated group under a binding personal data protection policy reviewed and certified by the PDPC Office, or, without an adequacy decision or such a policy, with **suitable safeguards** that make data subjects' rights enforceable, including effective legal remedies, under rules prescribed by the Committee. The PDPC has issued notifications on these safeguards; a lawyer must confirm which mechanism (for example standard contractual clauses) to use and its current wording.

## How this applies to obserp

| Deployment | Transfer? |
| --- | --- |
| Self-hosted on the operator's own machines in Thailand | No transfer by obserp. The operator must check its own choices (cloud backup, e-mail, webhooks, remote AI services). |
| Self-hosted on a cloud region outside Thailand | Transfer by the operator. The operator chooses the safeguard. |
| obserp-hosted cloud | Depends on sub-processor locations. Prefer Thailand; list every foreign location in [SUB-PROCESSORS-TEMPLATE.md](./SUB-PROCESSORS-TEMPLATE.md). |
| FDE / support access from outside Thailand | Remote access to data held in Thailand may be treated as a transfer. Assess it with a lawyer, record it, and use a safeguard if needed. |
| Local AI and OCR | Chat and OCR use a local model endpoint by default (see [`docs/PDPA_SECURITY_NOTES.md`](../../PDPA_SECURITY_NOTES.md)); on a desktop or server install the Go kernel refuses a model host that is not loopback ([AI runtime](../../../obserp/cmd/obserpd/ai_runtime.go), [test](../../../obserp/cmd/obserpd/ai_handlers_test.go)). Explicit model downloads contact a registry but send no business data. Evidence review 2026-12-02: the mobile shells run no model on the device; in mobile mode the kernel sends assistant requests to the configured server over a private Tailscale (`ts.net`) origin ([tailnet relay](../../../obserp/cmd/obserpd/tailnet_ai_relay.go)), so assess that network path as well. Re-assess if a remote model is ever configured. |

## Google Workspace: no health data

A hospital that uses Google Workspace beside obserp should treat Workspace as a foreign destination (facts checked on Google's pages, 2026-12-02):

- The data-region setting offers the United States, the European Union, or no preference. There is no Thailand option, and the Google Cloud Bangkok region that opened in January 2026 did not add one.
- Data regions cover data at rest in listed services on certain editions. They do not cover logs, cached content or unlisted services.
- The PDPC's two cross-border notifications took effect on 24 March 2024, so a transfer needs an adequate destination, a section 28 exception, or a section 29 safeguard.

Health data is sensitive data under section 26. The rule for a hospital deployment is therefore that **no health data is sent to Workspace**. Workspace may carry sign-in, the staff directory and non-clinical notices. It must not carry charge lines, patient identifiers, visit notes or documents scanned from a patient file.

Evidence review 2026-12-02: this rule is a configuration and policy commitment. The software guard that blocks health data before it reaches Workspace is being built and is not in this revision, so no test proves the rule yet. Until it merges, enforce the rule with Workspace's own data-loss-prevention policies and staff instruction. See also the [hospital standards crosswalk](../HOSPITAL-STANDARDS-CROSSWALK.md#pdpa-section-26-and-the-google-workspace-boundary).

## Transfer assessment checklist (per destination)

- [ ] Destination country / organisation and recipient: [Example Backup Storage Ltd., Singapore]
- [ ] Data categories and data subjects
- [ ] Basis: adequacy / s.28 exception / s.29 policy / s.29 suitable safeguards
- [ ] Safeguard document signed and stored privately
- [ ] Encryption in transit and at rest; who holds keys
- [ ] Onward transfers restricted
- [ ] Listed in the ROPA and privacy notice

---

> Fake data only.
