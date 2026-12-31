import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";
import DataFactoryPanel from "../components/ai/DataFactoryPanel";
import type { DataFactoryOverview } from "../components/ai/dataFactoryClient";
import KnowledgePage, { KnowledgeProblem, KnowledgeResults, KnowledgeStatusLine, LearnedList } from "../components/ai/KnowledgePage";
import { AuthContext, type SessionInfo } from "../components/AuthGate";
import { HttpError } from "../lib/api";
import { addKnowledge, forgetKnowledge, learnable, MAX_FILE_BYTES, type KnowledgeResponse } from "../lib/aiKnowledge";
import { I18nProvider } from "../lib/i18n";

vi.mock("@tanstack/react-router", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@tanstack/react-router")>()),
  Link: ({ children, to }: { children?: unknown; to?: string }) => <a href={to}>{children as never}</a>,
}));

const OWNER_SESSION: SessionInfo = {
  authenticated: true,
  email: "owner@example.com",
  role: "owner",
  permissions: ["platform:access"],
};

const MEMBER_SESSION: SessionInfo = {
  authenticated: true,
  email: "staff@example.com",
  role: "member",
  permissions: ["kb:read", "kb:ask"],
};

function renderWithAuth(session: SessionInfo, node: React.ReactNode, seedKnowledge?: KnowledgeResponse, seedOverview?: DataFactoryOverview): string {
  const qc = new QueryClient();
  if (seedKnowledge) {
    qc.setQueryData(["ai", "knowledge"], seedKnowledge);
  }
  if (seedOverview) {
    qc.setQueryData(["ai", "status"], { data_factory_enabled: true });
    qc.setQueryData(["ai", "data-factory", "overview"], seedOverview);
  }
  return renderToStaticMarkup(
    <QueryClientProvider client={qc}>
      <AuthContext.Provider
        value={{
          status: "authenticated",
          ready: true,
          session,
          signOut: async () => {},
          landing: false,
          clearLanding: () => {},
        }}
      >
        <I18nProvider>{node}</I18nProvider>
      </AuthContext.Provider>
    </QueryClientProvider>,
  );
}

describe("aiKnowledge client helpers", () => {
  it("accepts hospital document and scan formats up to 16 MB and rejects executables", () => {
    for (const name of ["sop.pdf", "handbook.docx", "tariff.xlsx", "rooms.csv", "form.jpg", "scan.png", "note.md"]) {
      expect(learnable(new File(["data"], name))).toBe(true);
    }
    expect(learnable(new File(["MZ"], "installer.exe"))).toBe(false);
    const oversized = { name: "huge.pdf", size: MAX_FILE_BYTES + 1 } as File;
    expect(learnable(oversized)).toBe(false);
  });

  it("sends selected role in upload FormData and surfaces duplicate count", async () => {
    const seenRoles: string[] = [];
    const fetchSpy = vi.fn(async (_input: RequestInfo | URL, init?: RequestInit) => {
      if (init?.body instanceof FormData) {
        seenRoles.push(String(init.body.get("role") ?? ""));
      }
      return new Response(
        JSON.stringify({
          added: 1,
          skipped: 0,
          duplicate: 1,
          status: { state: "learning", documents: 1, done: 0, total: 1, files: [] },
        }),
        { status: 200, headers: { "Content-Type": "application/json" } },
      );
    });
    const origFetch = globalThis.fetch;
    globalThis.fetch = fetchSpy as unknown as typeof fetch;
    try {
      const res = await addKnowledge(
        [
          { file: new File(["df"], "doctor-fee.docx"), folder: "" },
          { file: new File(["bad"], "bad.exe"), folder: "" },
        ],
        "accountant",
      );
      expect(seenRoles).toEqual(["accountant"]);
      expect(res.added).toBe(1);
      expect(res.skipped).toBe(1);
      expect(res.duplicate).toBe(1);

      await forgetKnowledge("doc:123");
      expect(String(fetchSpy.mock.calls[1]?.[0])).toContain("/api/v2/ai/knowledge?id=doc%3A123");
    } finally {
      globalThis.fetch = origFetch;
    }
  });
});

describe("KnowledgePage (/data-factory)", () => {
  const sampleRes: KnowledgeResponse = {
    added: 0,
    skipped: 0,
    status: {
      state: "ready",
      documents: 1,
      flagged: 1,
      updated_at: "2026-12-06T10:00:00Z",
      done: 2,
      total: 2,
      files: [
        {
          id: "doc:1",
          name: "doctor-fee-wht.docx",
          kind_label: "เอกสาร Word",
          source: "",
          state: "ready",
          status_th: "พร้อมใช้",
          role: "accountant",
          role_th: "เฉพาะฝ่ายบัญชีและการเงิน",
          updated_at: "2026-12-06T10:00:00Z",
        },
        {
          id: "doc:2",
          name: "washed-out-scan.jpg",
          kind_label: "ภาพถ่ายแบบฟอร์ม",
          source: "",
          state: "flagged",
          status_th: "ต้องตรวจสอบ",
          reason_th: "ภาพสแกนจางหรือเบลอจนอ่านไม่ได้ กรุณาสแกนใหม่ให้ตัวอักษรคมชัด",
          role: "",
          role_th: "ทุกคนในองค์กร",
          updated_at: "2026-12-06T09:59:00Z",
        },
      ],
    },
  };

  it("shows Thai ready/flagged status, guard reason, role badge, and admin-only ขั้นสูง for owner", () => {
    const html = renderWithAuth(OWNER_SESSION, <KnowledgePage />, sampleRes);
    expect(html).toContain("คลังความรู้ของ AI");
    expect(html).toContain("พร้อมใช้");
    expect(html).toContain("ต้องตรวจสอบ 1 รายการ");
    expect(html).toContain("เฉพาะฝ่ายบัญชีและการเงิน");
    expect(html).toContain("ภาพสแกนจางหรือเบลอจนอ่านไม่ได้");
    expect(html).toContain('data-testid="knowledge-role-select"');
    expect(html).toContain('data-testid="knowledge-advanced"');
  });

  it("says in Thai why the library is empty when the server refuses it, never a blank page", () => {
    const refused = renderWithAuth(OWNER_SESSION, <KnowledgeProblem error={new HttpError(403, "Data Factory access requires an owner or admin")} />);
    expect(refused).toContain('role="alert"');
    expect(refused).toContain("ผู้ดูแลเครื่องต้องเชื่อม Data Factory กับเวิร์กสเปซนี้ก่อน");
    const failed = renderWithAuth(OWNER_SESSION, <KnowledgeProblem error={new HttpError(500, "boom")} />);
    expect(failed).toContain("โหลดคลังความรู้ไม่สำเร็จ");
    expect(failed).toContain("ลองรีเฟรชหน้านี้");
    expect(failed).not.toContain("boom");
  });

  it("hides admin ขั้นสูง and drop area from non-admin members while keeping search", () => {
    const html = renderWithAuth(MEMBER_SESSION, <KnowledgePage />, sampleRes);
    expect(html).toContain('data-testid="knowledge-search"');
    expect(html).not.toContain('data-testid="knowledge-advanced"');
    expect(html).not.toContain('data-testid="knowledge-drop"');
  });

  it("renders status line and learned list cleanly for ready and flagged entries", () => {
    const statusHtml = renderWithAuth(OWNER_SESSION, <KnowledgeStatusLine status={sampleRes.status} onRetried={() => {}} />);
    const listHtml = renderWithAuth(OWNER_SESSION, <LearnedList status={sampleRes.status} onChanged={() => {}} />);
    const searchHtml = renderWithAuth(
      MEMBER_SESSION,
      <KnowledgeResults
        query="ค่าธรรมเนียมแพทย์"
        hits={[{ kind: "document", title: "doctor-fee-wht.docx", excerpt: "หักภาษี ณ ที่จ่าย ภ.ง.ด.53 3%", source: "คลังความรู้ AI" }]}
        onRead={() => {}}
      />,
    );
    expect(statusHtml).toContain("พร้อมใช้");
    expect(listHtml).toContain("เอกสาร Word");
    expect(listHtml).toContain("ต้องตรวจสอบ");
    expect(searchHtml).toContain("เอกสารที่ AI เรียนรู้");
  });

  it("fixes OPEN-LIST U15: Thai DataFactoryPanel has no English tabs and no satang wording", () => {
    const overview: DataFactoryOverview = {
      updated_at: "2026-12-06T10:00:00Z",
      platform: "darwin",
      store_dir: "/tmp/df",
      sessions: 10,
      messages: 40,
      pairs: 20,
      train_pairs: 12,
      brief_pairs: 5,
      sources_count: 1,
      media_count: 0,
      agents: [{ source: "obserp", label: "obserp", sessions: 10, messages: 40, color: "#0b6" }],
      recent: [],
      profile: { asked: 20, thai: 20, steer: 0, brief: 5, review: 2, summary: 1, ocr: 2, ocr_pairs: 2, ocr_test: 1 },
      recommendations: [],
      excluded: [],
      mcp_clients: [],
      train_ready: false,
      briefs_ready: true,
    };
    // Demo-only: the panel's picture reads its clock from window.location, which a server render lacks.
    vi.stubGlobal("window", { location: { search: "?clock=12:00" } });
    let html: string;
    try {
      html = renderWithAuth(OWNER_SESSION, <DataFactoryPanel />, undefined, overview);
    } finally {
      vi.unstubAllGlobals();
    }
    for (const forbidden of ["Workflow & Graph-Vector", "Bot Roles", "satang", "Fine-Tune", "Benchmark", "Graph-Vector & งานยาว"]) {
      expect(html, forbidden).not.toContain(forbidden);
    }
    expect(html).toContain("ขั้นตอนงานและกราฟความรู้");
    expect(html).toContain("บทบาทผู้ช่วย · ฝึกโมเดล · ทดสอบคุณภาพ");
  });

  it("counts only indexed documents in the header and surfaces failed rows cleanly", () => {
    const allFailed: KnowledgeResponse = {
      added: 0,
      skipped: 0,
      status: {
        state: "problem",
        problem: "failed",
        documents: 0,
        failed: 3,
        done: 3,
        total: 3,
        files: [
          {
            id: "doc:f1",
            name: "01-er-triage.pdf",
            kind_label: "เอกสาร PDF",
            source: "",
            state: "failed",
            status_th: "อ่านไม่สำเร็จ",
            reason_th: "บันทึกเอกสารเข้าคลังความรู้ไม่สำเร็จ กรุณาลองใหม่อีกครั้ง",
            updated_at: "2026-12-07T00:30:00Z",
          },
        ],
      },
    };
    const problemHtml = renderWithAuth(OWNER_SESSION, <KnowledgePage />, allFailed);
    expect(problemHtml).toContain('data-state="problem"');
    expect(problemHtml).toContain("มีปัญหา");
    expect(problemHtml).toContain("อ่านไม่สำเร็จ 3 รายการ");
    expect(problemHtml).toContain('data-testid="knowledge-retry"');
    expect(problemHtml).toContain("01-er-triage.pdf");
    expect(problemHtml).not.toContain("SQLSTATE");

    const mixedHtml = renderWithAuth(
      OWNER_SESSION,
      <KnowledgeStatusLine
        status={{ state: "ready", documents: 6, failed: 2, flagged: 1, updated_at: "2026-12-07T00:30:00Z", done: 9, total: 9, files: [] }}
        onRetried={() => {}}
      />,
    );
    expect(mixedHtml).toContain("พร้อมใช้");
    expect(mixedHtml).toContain("6 เอกสาร");
    expect(mixedHtml).toContain("อ่านไม่สำเร็จ 2 รายการ");
    expect(mixedHtml).toContain("ต้องตรวจสอบ 1 รายการ");
    expect(mixedHtml).toContain('data-testid="knowledge-retry"');

    const withArticlesHtml = renderWithAuth(
      OWNER_SESSION,
      <KnowledgeStatusLine status={{ state: "ready", articles: 156, documents: 10, done: 10, total: 10, files: [] }} onRetried={() => {}} />,
    );
    expect(withArticlesHtml).toContain("พร้อมใช้");
    expect(withArticlesHtml).toContain("156 บทความ · 10 เอกสาร");
  });
});
