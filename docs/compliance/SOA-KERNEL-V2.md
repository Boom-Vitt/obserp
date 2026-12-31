# Kernel v2 evidence pack (merged)

This file is kept so older references resolve. Its content was merged into the authoritative 93-control matrix on 2026-12-02 and is maintained only there.

- Control evidence for the Go kernel: [Statement of Applicability](./SOA.md), in the organisational and technological control rows.
- Agentic AI isolation and the local model evaluation: [kernel evidence annex](./SOA.md#kernel-evidence-annex).
- Hospital frameworks and the non-SaMD boundary: [hospital standards crosswalk](./HOSPITAL-STANDARDS-CROSSWALK.md).

Two citations in the earlier version pointed at a Dart key-lease and vault implementation that no longer exists. The mobile shells are now native Swift and Kotlin around the same Go kernel, so the surviving evidence is the [offline key lease](../../obserp/internal/syncmesh/lease.go) and the [page-AEAD store](../../obserp/internal/harnessdb/page_aead_vfs.go). Device-side key custody is recorded as a gap under control 8.24.
