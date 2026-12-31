import { createServer } from "node:http"
import { readFileSync } from "node:fs"
import { spawn } from "node:child_process"
import { createRequire } from "node:module"

const require = createRequire(import.meta.url)
const userId = "10000000-0000-4000-8000-000000000001"
const arcadeAdminId = "10000000-0000-4000-8000-000000000002"
const arcadeMemberId = "10000000-0000-4000-8000-000000000003"
const orgId = "20000000-0000-4000-8000-000000000001"
// Every module and its actions (lib/rbac/modules.ts ALL_PERMISSIONS): server actions check `<module>:<action>`.
const permissions = [...readFileSync("lib/rbac/modules.ts", "utf8").split("export type ModuleKey")[0].matchAll(/key: "([a-z_]+)"/g)].flatMap(match => ["access", "create", "edit", "approve", "delete"].map(action => `${match[1]}:${action}`))
const now = "2026-11-10T00:00:00.000Z"
const arcadeSettings = { weights: { sales: 30, activities: 20, documents: 20, tasks: 20, games: 10 }, caps: { sales: 10, activities: 40, documents: 30, tasks: 20, games: 500 }, visibility: "admins", top_n: 10 }
let arcadeHidden = false
let arcadePoints = 0
const arcadeSessions = new Map()
const arcadeQuestions = []
const api = createServer((request, response) => {
  const url = new URL(request.url, "http://127.0.0.1")
  let actorId = userId
  try {
    const claims = JSON.parse(Buffer.from((request.headers.authorization ?? "").split(".")[1] ?? "", "base64url").toString())
    if (claims.sub === arcadeAdminId || claims.sub === arcadeMemberId) actorId = claims.sub
  } catch { /* Synthetic unsigned fixture claims have no authority outside this test server. */ }
  const arcadeAdmin = actorId !== arcadeMemberId
  response.setHeader("content-type", "application/json")
  response.setHeader("access-control-allow-origin", "http://127.0.0.1:3200")
  response.setHeader("access-control-allow-headers", "apikey,authorization,content-type,x-client-info")
  if (request.method === "OPTIONS") { response.writeHead(204).end(); return }
  if (["expense_approval_assignments", "read_pos_payment_settings", "list_pos_reviews", "commission_report", "replenishment_plan", "list_pos_shifts", "list_clinic_charts", "break_glass_queue", "break_glass_summary", "list_health_record_refs", "chat_overview", "chat_discover", "record_activity_assignees", "audit_crosscheck_assignees", "data_access_bulk_actors", "stock_moves_page", "list_my_sessions", "list_finance_lock_reopen_requests", "payroll_my_payslips", "payroll_employees", "payroll_my_tax_certificates", "pending_postings", "accounting_period_blockers"].some(name => url.pathname === `/rest/v1/rpc/${name}`)) {
    response.end("[]")
    return
  }
  if (request.method === "POST" && url.pathname === "/rest/v1/rpc/accounting_close_policy") {
    response.end("{}")
    return
  }
  if (request.method === "POST" && url.pathname === "/rest/v1/rpc/posting_setup") {
    response.end(JSON.stringify({ periodRule: "closed_only", modes: { vendor_bill: "manual", vendor_payment: "manual", expense_claim: "manual" }, rules: [] }))
    return
  }
  if (url.pathname === "/rest/v1/rpc/learning_manage_view" && url.searchParams.has("p_course_id")) {
    response.end("null")
    return
  }
  // The request limiter (lib/http/rate-limit.ts) fails closed, so server actions need it to admit the fixture.
  if (url.pathname === "/rest/v1/rpc/consume_guardrail_limit" && request.method === "POST") {
    response.end(JSON.stringify({ ok: true }))
    return
  }
  // Page renders ask for the signed-in workspace in one call (lib/session-context.ts) instead of reading the tables one by one.
  if (url.pathname === "/rest/v1/rpc/session_context" && request.method === "POST") {
    const context = { session_valid: true, user_id: actorId, session_id: null, email: "theme@example.invalid", org_id: orgId, org_name: "Example Company", role: arcadeAdmin ? "owner" : "member", assurance: "allowed", has_verified_totp: true, permissions, segment: "sme", locale: "en", display_mode: null, sso_org_id: null }
    response.end(JSON.stringify(request.headers.accept?.includes("vnd.pgrst.object") ? context : [context]))
    return
  }
  if (["clinic_appointment_command", "hr_employee_command", "customer_migration", "data_factory", "data_migration", "migration_cutover"].some(name => url.pathname === `/rest/v1/rpc/${name}`) && request.method === "POST") {
    let body = ""
    request.on("data", chunk => { body += chunk; if (body.length > 16000) request.destroy() })
    request.on("end", () => {
      try {
        const { p_command: command } = JSON.parse(body)
        if (url.pathname.endsWith("clinic_appointment_command") && command === "workspace") {
          response.end(JSON.stringify({ manager: true, services: [], rooms: [], practitioners: [], clients: [], hours: [], appointments: [] }))
        } else if (url.pathname.endsWith("hr_employee_command") && command === "list") {
          response.end(JSON.stringify({ employees: [], documents: [], total: 0, reminders: [], reminder_total: 0, settings: { enabled: false, lead_days: 30 } }))
        } else if ((url.pathname.endsWith("customer_migration") || url.pathname.endsWith("data_migration") || url.pathname.endsWith("data_factory")) && ["list", "keys"].includes(command)) {
          response.end("[]")
        } else if (url.pathname.endsWith("data_factory") && command === "dataset") {
          response.end(JSON.stringify({ generated_at: now, include_pii: false, truncated: false, runs: [], fields: {}, rows: [] }))
        } else if (url.pathname.endsWith("data_factory") && command === "lineage") {
          const counts = { raw: 0, cleaned: 0, rejected: 0, duplicates: 0 }
          response.end(JSON.stringify({ offset: 0, total: 0, rows: [], fields: [], undo_log: [], run: { id: JSON.parse(body).p_data.id, dataset: "customers", parser: "csv", file_name: "synthetic.csv", file_sha256: "0".repeat(64), file_bytes: 0, batch_id: null, batch_source: null, counts, created_at: now, reverted_at: null, undo: null, evidence_erased_at: null, status: "imported" } }))
        } else if (url.pathname.endsWith("migration_cutover") && command === "status") {
          response.end("null")
        } else response.writeHead(403).end("{}")
      } catch { response.writeHead(400).end("{}") }
    })
    return
  }
  const readRpcs = {
    workspace_admission: true,
    list_clinic_note_templates: [],
    hr_list_ssf_employees: [],
    customer_statement: null,
    customer_segments_overview: { segments: [], tags: [] },
    break_glass_status: { enabled: false, manuallyEnabled: false, grantMinutes: 15, reviewDueHours: 24, eligible: false },
    month_end_checklist: { month: "2026-10", periodEnd: "2026-10-31", lockDate: null, template: [{ key: "reconciliation", titleEn: "Reconciliation", titleTh: "กระทบยอด" }], tasks: [], owners: [] },
  }
  const rpcName = url.pathname.replace("/rest/v1/rpc/", "")
  if (Object.hasOwn(readRpcs, rpcName)) {
    response.end(JSON.stringify(readRpcs[rpcName]))
    return
  }
  if (rpcName === "customer_broadcast_list" || rpcName === "list_clinic_visit_notes") {
    response.writeHead(403).end(JSON.stringify({ code: rpcName === "customer_broadcast_list" ? "P0002" : "42501" }))
    return
  }
  if (url.pathname === "/rest/v1/rpc/ops_health_snapshot") {
    response.end(JSON.stringify({ observed_at: now, threshold_days: 7, job_stale_minutes: 15, sections: {}, jobs: null, agent: null }))
    return
  }
  if (url.pathname === "/rest/v1/rpc/api_client_access_policy") {
    response.end(JSON.stringify({ preset: "standard", access_seconds: 900, refresh_seconds: 3600, review_days: 30, deny_global_wildcard: true }))
    return
  }
  if (url.pathname === "/rest/v1/rpc/read_financial_settings") {
    const settings = { cash_balance_satang: 0, monthly_burn_satang: null }
    response.end(JSON.stringify(request.headers.accept?.includes("vnd.pgrst.object") ? settings : [settings]))
    return
  }
  if (url.pathname === "/rest/v1/rpc/my_permissions") {
    response.end(JSON.stringify(permissions))
    return
  }
  if (request.method === "POST" && url.pathname === "/rest/v1/rpc/inventory_snapshot") {
    response.end(JSON.stringify({ products: [], balances: [] }))
    return
  }
  // Synthetic arcade commands change this fixture's memory only; no database is connected.
  if (url.pathname === "/rest/v1/rpc/company_arcade_command" && request.method === "POST") {
    let body = ""
    request.on("data", chunk => { body += chunk; if (body.length > 16000) request.destroy() })
    request.on("end", () => {
      try {
        const { p_input: input, p_org_id: org } = JSON.parse(body)
        if (org !== orgId) { response.writeHead(403).end("{}"); return }
        if (input.operation === "start") {
          const session = { id: `30000000-0000-4000-8000-${String(arcadeSessions.size + 1).padStart(12, "0")}`, game: input.game, wait_ms: input.game === "reaction" ? 100 : 0, finished: false, challenge: input.game === "quiz" ? { questions: [{ prompt: "Which system do we use?", choices: ["obserp", "Example system"] }] } : input.game === "typing" ? { text: "Together we build a better company" } : {} }
          arcadeSessions.set(session.id, session)
          response.end(JSON.stringify({ ok: true, session })); return
        }
        if (input.operation === "finish" && arcadeSessions.has(input.session_id)) {
          arcadePoints += 20
          response.end(JSON.stringify({ ok: true, points: 20 })); return
        }
        if (input.operation === "opt_out") { arcadeHidden = input.hidden; response.end(JSON.stringify({ ok: true })); return }
        if (arcadeAdmin && input.operation === "settings") { Object.assign(arcadeSettings, input.settings); response.end(JSON.stringify({ ok: true })); return }
        if (arcadeAdmin && input.operation === "question") { arcadeQuestions.push({ ...input, id: `question-${arcadeQuestions.length + 1}`, active: true }); response.end(JSON.stringify({ ok: true })); return }
        if (arcadeAdmin && input.operation === "disable_question") { const question = arcadeQuestions.find(value => value.id === input.question_id); if (question) question.active = false; response.end(JSON.stringify({ ok: true })); return }
        response.writeHead(400).end("{}");
      } catch { response.writeHead(400).end("{}") }
    })
    return
  }
  if (url.pathname === "/rest/v1/rpc/company_arcade_snapshot" && request.method === "GET") {
    const gamesOnly = url.searchParams.get("p_period") === "games"
    response.end(JSON.stringify({ settings: arcadeSettings, opt_out: arcadeHidden, rows: [{ user_id: actorId, name: "Arcade reviewer", rank: 2, score: gamesOnly ? arcadePoints : 12.5, game_points: arcadePoints, is_self: true, hidden: arcadeHidden }], questions: arcadeAdmin ? arcadeQuestions.filter(value => value.active) : [], period_start: gamesOnly ? null : "2026-11-08T17:00:00Z", period_end: gamesOnly ? null : "2026-11-15T17:00:00Z" }))
    return
  }
  if (!["GET", "HEAD"].includes(request.method)) {
    response.writeHead(403).end(JSON.stringify({ message: "Synthetic fixture is read-only" }))
    return
  }
  if (url.pathname === "/auth/v1/user") {
    response.end(JSON.stringify({ id: actorId, email: "theme@example.invalid", role: "authenticated", aud: "authenticated", created_at: now, app_metadata: { provider: "email", providers: ["email"] }, user_metadata: {}, factors: [{ id: "synthetic-factor", factor_type: "totp", status: "verified", created_at: now, updated_at: now }] }))
    return
  }
  if (!url.pathname.startsWith("/rest/v1/")) {
    response.writeHead(404).end(JSON.stringify({ message: "No synthetic resource" }))
    return
  }
  const table = url.pathname.slice("/rest/v1/".length)
  const rows = {
    memberships: [{ user_id: actorId, org_id: orgId, role: arcadeAdmin ? "owner" : "member", created_at: now }],
    organizations: [{ id: orgId, name: "Example Company" }],
    profiles: [{ id: actorId, locale: "en", full_name: "Theme reviewer", display_mode: null, segment: "sme" }],
    org_settings: [{ org_id: orgId, cash_balance_satang: 0, monthly_burn_satang: null, public_document_refs_enabled: false }],
  }[table] ?? []
  response.setHeader("content-range", rows.length ? `0-${rows.length - 1}/${rows.length}` : "*/0")
  if (request.method === "HEAD") { response.end(); return }
  response.end(JSON.stringify(request.headers.accept?.includes("vnd.pgrst.object") ? rows[0] ?? null : rows))
})
api.listen(0, "127.0.0.1", () => {
  const port = api.address().port
  const child = spawn(process.execPath, [require.resolve("next/dist/bin/next"), "start", "--hostname", "127.0.0.1", "--port", "3200"], {
    stdio: "inherit",
    env: { ...process.env, NEXT_PUBLIC_SUPABASE_URL: `http://127.0.0.1:${port}`, NEXT_PUBLIC_SUPABASE_ANON_KEY: "synthetic-test-anon", SUPABASE_SERVICE_ROLE_KEY: "synthetic-unused", NEXT_PUBLIC_APP_URL: "http://127.0.0.1:3200", OLLAMA_HOST: "127.0.0.1:1", RESEND_API_KEY: "", OBSERP_NATIVE: "0", ERP_NETWORK_PREVIEW: "1", ERP_BLUEPRINT_PREVIEW: "1" },
  })
  for (const signal of ["SIGINT", "SIGTERM"]) process.once(signal, () => child.kill(signal))
  child.once("error", error => { console.error(error); api.close(() => process.exit(1)) })
  child.once("exit", code => api.close(() => process.exit(code ?? 0)))
})
