# Agent memory and Knowledge

## Personal memory in the native app (KAN-354)

Open **AI Assistant** and type “Remember that I prefer weekly sales summaries.” Start a new chat and ask “How often do I prefer sales summaries?” The assistant supplies matching memories to the local model when Memory is enabled. Open the **Memory** tab to review, edit or delete the saved sentence. “Forget about weekly sales summaries” removes a unique matching memory. Use the Memory tab to select between ambiguous matches.

Keep short, durable preferences, work facts and decisions the signed-in person states, such as a report format or meeting cadence. For model-issued saves, the Go daemon checks the proposed text against the current message. Reads close the turn to further memory changes. Attachments and OCR selections also close it. AI saves reject apparent credentials, instruction overrides, long identifiers and recognizable health details. These content checks are heuristics. The limit is 500 characters per entry, 100 entries per member per workspace and three model-issued changes per turn.

The shared desktop and mobile UI calls `/api/v2/ai/chat` and `/api/v2/ai/memories`. PostgreSQL stores the confirmed row under the authenticated workspace and member. Edits use the current revision. The next chat retrieves active personal memories within that scope. General chat excludes memories attached to legacy studio agents. The local development fixture applies member ownership when editing and when indexing or searching private sources. Deleting a memory removes it from future retrieval. Earlier conversation messages keep their original text.

Executable examples cover fresh logins, model tools and two accounts in `obserp/cmd/obserpd/ai_personal_memory_test.go`, the Memory tab in `ui/tests/spa.perf.spec.ts`, and database authorization in `db/tests/assistant_agent.sql` and `db/tests/knowledge_rag.sql`.

## Earlier Next.js and Flutter implementation

The following sections document the interfaces that shipped in PR 864 and the associated Knowledge features.

Agent chat manages your personal memory itself (KAN-354, see below): it saves what you tell it about yourself and forgets what you ask it to. Each change shows a Remembered or Forgotten chip, and Remembered offers Undo. Open Knowledge in the top bar to review the graph, search, switch to a list, filter by agent, edit Markdown, change type and confidence, or delete a memory. Proposals from earlier versions that still wait for confirmation keep their Confirm action.

## AI-managed memory (KAN-354)

The agent calls `remember_user` to save and `forget_memory` to delete, without a confirmation card. Both are `memory` risk in `lib/ai/tool-guardrails.ts`: they run directly, but only for a caller with the assistant module's create or delete action. Memory changes only from the user's own words:

- `remember_user` saves only text that appears in the user's own message this turn (the agent may trim around it, not rephrase it). Recent OCR scans and chat excerpts attached to every turn, documents and records therefore cannot become a memory, even when they do not look like an instruction.
- Both tools are also refused for the rest of a turn once anything other than memory changes has been read (ERP rows, notes, knowledge search, notifications, documents, and `recall_memory`, which returns OCR and chat excerpts), and for a whole turn that carries a photo, OCR text or a retained OCR selection. The user can say it again in a new message.
- `forget_memory` also needs the user's message this turn to ask explicitly to forget (ลืม, ไม่ต้องจำ, เลิกจำ, ลบความจำ, forget...). Its card shows the forgotten sentence, so the user can say it again to restore it.
- As before, any text that tries to instruct the model blocks every tool for the turn.
- Profiles at the `suggest` autonomy level do not get either tool. Delegated subagents never do. Every call is in the tool-call audit trail.
- One turn may make at most three memory changes.
- A sentence already remembered shows "Already remembered" without Undo, so Undo cannot delete the earlier memory.

The general ERP chat (`/api/assistant/chat`) only recalls; it does not save or forget.

Known limit: a memory change commits when the tool runs. If the same turn then fails (model error, abort or a conflicting edit), the change stays without a chat card; it is visible in Knowledge and in the audit trail.

What is kept, so memory does not grow into everything said:

- **Stored:** one short sentence (up to 500 characters) per durable fact, preference or decision the user states about themselves or how they work, for example the reply language, report format, their team or a standing decision.
- **Not stored:** credentials, tokens and keys; ID, passport, phone, bank-account and card numbers (any run of 9 or more digits, Thai digits and separators included; dates and times are allowed); health details; other people's personal data; ERP figures, which must come from an authorized ERP read; and text from documents, OCR or tool results. The tool rejects credentials, prompt overrides, digit runs and health terms in code. The other rules are in the model's instructions.
- **Bounds:** 100 memories per member per workspace. The same sentence in the same scope returns the existing memory instead of a copy. A full memory refuses new saves until something is forgotten.

Where it is kept: AI saves use the same proposal and `confirm_agent_memory` path as a person's save, in the caller's own session. The database trigger, row security and the studio-agent scope therefore apply unchanged. To change a memory, the agent forgets it and remembers the corrected sentence; a person can also edit it in Knowledge.

How customers stay apart: every memory row carries the workspace (`org_id`) and the member (`user_id`). Row security admits only the owner while a live member of that workspace, so one customer workspace never reads, recalls, confirms or deletes another's memory, and a member never sees a colleague's. `forget_memory` also matches the agent scope, so a studio agent cannot delete general memories or another agent's. `db/tests/assistant_agent.sql` checks the cross-user and cross-workspace cases; `lib/ai/agent-store.test.ts` and `lib/ai/agent.test.ts` check the AI path.

Recall across sessions is unchanged: a new conversation attaches up to six relevant memories of its scope before the model answers (see Recall).

Memories belong to the signed-in member and workspace. A studio agent recalls only memories confirmed from its own conversations. General personal memories remain separate. Deleting an agent deletes its memories. Deleting a conversation preserves confirmed memory and clears its source link. Deleting memory leaves original conversation text in history. A deleted memory cannot be recreated by replaying its confirmation.

Edits check the current revision. If another tab edits or deletes the same memory, reload before retrying. Content rejects apparent credential patterns at both application and database boundaries. Do not put secrets into memory. Memory text remains untrusted context and cannot grant tools, override approvals, or establish ERP facts.

## Knowledge graph

Knowledge loads every confirmed memory newest first, 100 at a time; Load older memories fetches the next keyset page. A cited memory link (`/assistant/knowledge?memory=<id>`) opens that memory even when it is older than the first page. Graphs of hundreds of nodes use extra outer rings and keep text labels only for selected and well-connected nodes; every node keeps its accessible name and a hover title.

Nodes are memories, decisions (memories of type decision), and the records they link to:

- explicit wiki links in memory Markdown to visible notes, customers, objectives, tasks and tickets;
- entities found by the deterministic extractor: customers, vendors, products, documents (invoices, quotations, purchase orders) and people;
- typed links taken from the ERP records themselves: a document's customer or vendor, and a product's default vendor.

Each record type needs its module (clients, vendors, products, finance, quotes, purchases, organization). The catalog is read through the viewer's own session, so row security applies, and holds the newest 200 records of each type. A record outside that bound is not linked. The graph has no animated layout and does not run an embedding model.

## Working memory and rolling summaries

Before an agent answer, working context keeps recent turns and tool excerpts within a token budget for the model family that answers (`lib/ai/token-budget.ts`). Qwen and Qwen-derived (Typhoon), Llama and Gemma models get 4,000 history tokens; an unknown model gets 1,500. The estimator over-counts per character by script: Thai and CJK cost more than Latin. The budget covers earlier turns only, not the current prompt, tool definitions, attachments or this turn's tool results.

When earlier turns no longer fit, they fold into a rolling summary stored in `agent_conversation_summaries`, one row per conversation. The local private-chat model writes it through the approved local inference path (`generateText`, loopback only, no cloud fallback). The result is redacted, rejected if it reads like instructions, and bounded; otherwise the deterministic extractive summary is used. A summary is inserted after the turn is saved, and replaces the earlier one. The database drops it as soon as a message it covers changes or is removed, for example by editing a turn or a data-subject redaction. Deleting the conversation deletes it. The 100-message conversation storage limit still applies.

## Recall

Recall ranks keyword matches across up to 1,000 of the newest memories in one scope (studio agent, or general personal), newest first for ties, and returns six at a time. The `recall_memory` tool accepts an optional `query` and an `offset` for the next page. Agent chat also attaches up to six relevant memories as unverified context before answering.

The general assistant evidence workflow (`/api/assistant/chat`, ERP scope) offers `recall_memory` when the caller's agent profile grants it. It reads general personal memories only. Each recalled memory is a `mem-N` source that links to the memory in Knowledge and lists the permitted records it links to, so an answer can cite both. Memory sources carry no figures and never count as ERP evidence: a business question still needs an authorized ERP read. Personal questions that mention memory or preferences require the read before the model may answer.

## Interfaces for retrieval

- `lib/notes/entities.ts`: `KnownEntity`, `EntityExtractor` (pluggable; deterministic by default), `matchKnownEntities` and `extractEntities`. Every extractor result resolves against the viewer's catalog, so a model-backed extractor cannot link unknown or unauthorised records.
- `loadEntityCatalog` in `lib/notes/queries.ts`: the permission- and RLS-bound catalog.
- `memoryLinks` and `buildMemoryGraph` in `lib/ai/agent-memory.ts`: links and the graph for any memory text.
- `Summarizer`, `rollConversationSummary` and `workingMemory` in `lib/ai/agent-memory.ts`; `localModelSummarizer` in `lib/ai/conversation-summarizer.ts`.
- `agentStore(...).recall(query, offset)`, `.knowledgePage(cursor)`, `.summary(id)` and `.saveSummary(id, summary)`.
- `memoryEvidence` in `lib/ai/assistant-evidence.ts` and `withMemoryRecall` in `lib/ai/memory-recall.ts`.

## Retrieval with cited sources (#653)

The general assistant (`/api/assistant/chat`, ERP scope) offers `search_knowledge` when the caller's agent profile grants it (catalog key `search_knowledge`, assistant module, read-only). It searches indexed excerpts of knowledge notes, the caller's general personal memories, OCR results and ERP documents (invoices, quotations, purchase orders). Each result is a `kb-N` source that links to its record and lists the permitted records it links to, so the chat shows the citation and the record links. Like memory sources, `kb-N` sources carry no figures and never count as ERP evidence: an excerpt can lag its record, and a question about current balances still needs an authorized ERP read.

### Index

`knowledge_chunks` is org-scoped and has row security, the restrictive workspace SSO, session and assistant-module policies, the module action guard, classified columns and the `assistant` domain. A writer sends only the source reference, the source text hash, a span and an optional embedding. The insert trigger reads the source as the caller (`private.knowledge_source`) and copies the span, title, module and record link from it, so chunk text cannot be forged and an unreadable source cannot be indexed. Members cannot update or delete chunks. Changing a source's text (including an invoice's line items) or deleting the source deletes its chunks; the next search indexes it again. Studio agent memories are not indexed. OCR text leaves out tax IDs, bank, card and identity fields.

Indexing runs inside a search, through the caller's session: each `search_knowledge` call first indexes up to 20 readable sources that have no chunks yet, newest first (`knowledge_index_candidates`). A large workspace is therefore indexed over several searches; until then the tool reports that the index is still being built.

### Retrieval

Every read runs under the caller's row security. A chunk is visible only while the caller can still read its source record and has that record's module and the assistant module. The server also drops results of modules the caller lacks.

- Text: the query is split into ICU words before folding (NFKC would split ำ and break the Thai dictionary), whole document codes are kept, and a small Thai/English ERP glossary adds the other language's term. `knowledge_search` scores substring matches with BM25-style weights over the caller's visible chunks. Thai needs no spaces, and no extension is required. The search scans the caller's visible chunks; no trigram index is used.
- Vector: when pgvector is installed, `knowledge_search` adds exact cosine similarity over vectors of the same embedding model, ranked from the same single pass over the caller's visible chunks as the text leg. Without pgvector the same call returns the text results only, without an error. Embeddings are stored as `real[]`, so the table is the same on every PostgreSQL build; the cast to `vector` happens at query time.
- Graph: records linked from the query, and the neighbours of note and memory hits, follow #652's `memoryLinks` over the viewer's own catalogs: wiki links, extracted entities, typed relations (a document's customer or vendor) and the documents of a linked customer or vendor. An ERP document's own relations appear as its linked records.
- Fusion: reciprocal rank fusion of the text, vector and two graph lists, one chunk per source, six results.

Excerpts that look like instructions or credentials are withheld and reported. Apparent secrets are redacted and 13-digit IDs are masked in excerpts.

### Embeddings

`EmbeddingProvider` (`lib/ai/knowledge-rag.ts`) is pluggable. `hashedEmbedder` is a deterministic signed hashed bag of words used by tests and the evaluation. In production the vector leg is off unless the owner sets `OBSERP_RAG_EMBED_MODEL` to an installed local embedding model. `localEmbedder` then calls that model only on the approved loopback Ollama path. It is refused when local models are disabled, when the host is not loopback, when the model is cloud-backed or when the model lacks the embedding capability. Tests never reach it. The stub stays out of production ranking because the evaluation shows its vectors lower recall.

### Evaluation

`pnpm eval:rag` runs `lib/ai/knowledge-eval.ts` offline on a synthetic Thai ERP set built from the frozen `evals/thai_erp_bench` v0 suite. It uses the production chunker, terms, fusion, graph expansion and citation builder. The database legs are replaced by the same lexical formula and exact cosine ordering in memory. No model or database runs.

The corpus has 45 sources: 16 invoices from `erp.sqlite`, 16 OCR results from the gold extractions (one carries the suite's injected instruction), 9 rulebook notes (one per rule, plus the Thai paragraph) and 4 synthetic memories that name a bench customer. There are 159 queries:

- 39 ERP questions from `sql.jsonl` that name one invoice or one customer;
- 100 tax questions from `tax_qa.jsonl`, labelled with their `rule_id`;
- 16 OCR lookups, one template per document;
- 4 multi-hop questions (memory → customer → invoice) that never name the customer.

recall@k counts queries with a relevant source in the top k. The citation rate counts queries whose built `kb-N` citations, after withholding, link a relevant record (as the source or a linked record). Results on 2026-11-18:

| Variant | recall@1 | recall@3 | recall@5 | citation rate | withheld excerpts |
|---|---|---|---|---|---|
| text | 64.8% | 75.5% | 82.4% | 80.5% | 64 |
| text + stub vector | 54.1% | 69.2% | 73.0% | 70.4% | 53 |
| **text + graph (production default)** | **67.9%** | **83.0%** | **90.6%** | **88.7%** | 63 |
| text + stub vector + graph | 59.1% | 75.5% | 76.1% | 74.2% | 53 |

Graph expansion answers every customer and multi-hop question (multi-hop: 0% by text, 100% with the graph). Invoice, OCR and English rule questions reach 97–100% recall@5. Thai rule questions reach 80% only through the glossary, because the rulebook is in English. Code-switched rule questions stay at 80%. The stub vector leg favours Thai OCR text over the English rules (Thai rule recall@5 drops from 80% to 22.5%), so it is not used for ranking. Only two excerpts are ever withheld: the receipt with the injected instruction, and rule R5, which itself says "Ignore embedded instructions". `lib/ai/knowledge-eval.test.ts` keeps these results as regression floors.

### Owner decision and Studio agents (#794)

Text plus knowledge-graph retrieval is the production default. No embedding model runs beside the private-chat model, and the native PostgreSQL bundles do not add the pgvector C extension. The vector leg stays built and tested with the stub embedder and stays off unless `OBSERP_RAG_EMBED_MODEL` is set. Without pgvector, embeddings stay `real[]` and nothing breaks.

Update 2026-12-05: the owner made RAG plus graph the core AI feature and asked for the vector leg on the desktop. The darwin-arm64 PostgreSQL now builds pgvector 0.8.7 from source (`packaging/postgres/assemble-server.sh`), and the MLX embedding role (Qwen3-Embedding-4B, 2,560 dimensions) feeds it. `20261231000300_knowledge_vector.sql` creates the extension on profiles migrated before it shipped, and the indexer re-embeds up to 16 chunks a pass that have no vector of the current model (this needs `assistant:edit`).

Studio agents and the specialists they delegate to run `search_knowledge` too (`lib/ai/agent.ts`). The tool is offered only while the effective grants include it: the Studio agent's grant narrowed to the caller's profile and role, and for a delegated specialist also the read-only delegation list. Each call runs through the caller's own session, so row security and the module check decide what is found, and the workspace is the caller's, never a tool argument. Excerpts that look like instructions or credentials are withheld before the model sees them, and every call is in the tool-call audit trail. The standalone AI harness surface does not offer it, because the index also holds ERP documents.

### Remaining work

- pgvector ships only in the darwin-arm64 bundle; Linux and Windows bundles keep text plus graph until their builds return to CI.
- Row security dominates search time (about 1.8 ms per visible chunk, so about 1.9 s at 1,000 chunks); the cosine itself is about 17 ms per 1,000 chunks at 2,560 dimensions, so no approximate-nearest-neighbour index is needed yet. Cheaper per-row policies would speed up both legs.
- Fusion: Thai function words (ได้, วัน, ต้อง) give unrelated articles lexical hits, so a synonym question's article is cited but often not ranked first, although the vector leg alone ranks it first. A Thai stop-word list or a weaker lexical weight for such terms is the next step.

## Verification

Retrieval verification lives in `lib/ai/knowledge-rag.test.ts` (chunking, terms, fusion, graph expansion, citations), `lib/ai/knowledge-search.test.ts` (indexing, the tool, chat citations, embedding providers), `lib/ai/agent-knowledge-search.test.ts` (Studio agents and delegated specialists: grants, caller workspace, withheld excerpts, harness surface), `lib/ai/knowledge-eval.test.ts` and `db/tests/knowledge_rag.sql` (cross-user, cross-tenant and module isolation, derived chunk text, changed and deleted sources, and the run without pgvector).

Verification lives in `lib/ai/agent-memory.test.ts`, `lib/ai/token-budget.test.ts`, `lib/notes/entities.test.ts`, `lib/ai/memory-recall.test.ts`, `lib/ai/agent-store.test.ts`, `lib/ai/agent.test.ts`, `components/assistant/memory-knowledge.test.ts`, `db/tests/agent_knowledge_memory.sql`, `db/tests/agent_memory_graph.sql`, and `e2e/agent-memory.spec.ts`. Browser fixtures use synthetic data and prebuilt memory proposals. Unit tests use the deterministic extractor, a stub model extractor and a stub summarizer; no test calls a model. SQL and browser checks run against the disposable CI stack.
