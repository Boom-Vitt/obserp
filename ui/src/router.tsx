import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createRootRoute, createRoute, createRouter, Outlet, redirect, useParams } from "@tanstack/react-router";
import { lazy, Suspense, type ComponentType } from "react";
import { AppShell, NoAccessPage } from "./components/AppShell";
import { AuthGate, useAccess } from "./components/AuthGate";
import { DisplayModeProvider } from "./components/DisplayModeProvider";
import { RouteError } from "./components/RouteError";
import { ToastProvider } from "./components/ToastProvider";
import { HOSPITAL_PATHS, ROUTE_ALIASES } from "./lib/access";
import { I18nProvider } from "./lib/i18n";
import { ThemeProvider } from "./lib/theme";
import { DashboardPage } from "./routes/dashboard";

function lazyPick<M, K extends keyof M>(load: () => Promise<M>, key: K) {
  return lazy(() => load().then((m) => ({ default: m[key] as ComponentType })));
}

const ErpHubPage = lazyPick(() => import("./routes/erp-hub"), "ErpHubPage");

// Lazy route barrels stay out of the initial entry bundle so cold boot only parses the shell and home route.
const loadCommercial = () => import("./routes/commercial");
const AppointmentsPage = lazyPick(loadCommercial, "AppointmentsPage");
const ClientsPage = lazyPick(loadCommercial, "ClientsPage");
const ClinicChartsPage = lazyPick(loadCommercial, "ClinicChartsPage");
const CrmPage = lazyPick(loadCommercial, "CrmPage");
const DealsPage = lazyPick(loadCommercial, "DealsPage");
const PosPage = lazyPick(loadCommercial, "PosPage");
const TelesalePage = lazyPick(loadCommercial, "TelesalePage");
const HospitalDeskPage = lazyPick(() => import("./routes/commercial/HospitalDeskPage"), "HospitalDeskPage");

const loadFinance = () => import("./routes/finance");
const ExpensesPage = lazyPick(loadFinance, "ExpensesPage");
const FinancePage = lazyPick(loadFinance, "FinancePage");
const PurchasesPage = lazyPick(loadFinance, "PurchasesPage");
const QuotesPage = lazyPick(loadFinance, "QuotesPage");
const ReportsPage = lazyPick(loadFinance, "ReportsPage");
const VendorsPage = lazyPick(loadFinance, "VendorsPage");

const loadOps = () => import("./routes/ops");
const HrPage = lazyPick(loadOps, "HrPage");
const InventoryPage = lazyPick(loadOps, "InventoryPage");
const PayrollPage = lazyPick(loadOps, "PayrollPage");
const ProductsPage = lazyPick(loadOps, "ProductsPage");
const RequisitionsPage = lazyPick(loadOps, "RequisitionsPage");
const SettingsPage = lazyPick(loadOps, "SettingsPage");
const WarehousePage = lazyPick(loadOps, "WarehousePage");

const loadWorkspace = () => import("./routes/workspace");
const AiPage = lazyPick(loadWorkspace, "AiPage");
const ChatPage = lazyPick(loadWorkspace, "ChatPage");
const DataFactoryRoutePage = lazyPick(loadWorkspace, "DataFactoryRoutePage");
const DrivePage = lazyPick(loadWorkspace, "DrivePage");
const LearnPage = lazyPick(loadWorkspace, "LearnPage");
const MeetingsPage = lazyPick(loadWorkspace, "MeetingsPage");
const NotesPage = lazyPick(loadWorkspace, "NotesPage");
const OcrPage = lazyPick(loadWorkspace, "OcrPage");
const RemoteControlPage = lazyPick(loadWorkspace, "RemoteControlPage");
const CitedNote = lazy(() => import("./routes/workspace/CitedNote").then((m) => ({ default: m.CitedNote })));

const MenuPage = lazyPick(() => import("./routes/menu"), "MenuPage");
const HospitalPage = lazy(() => import("./routes/hospital"));
const ErpSuitePage = lazy(() => import("./routes/erp-suite"));
const KbManagePage = lazy(() => import("./routes/kb-manage"));
const StudioPage = lazy(() => import("./routes/studio"));
const PlannerPage = lazy(() => import("./routes/ops/Planner"));
const OrgChartPage = lazyPick(() => import("./routes/ops/OrgChart"), "OrgChartPage");
const AccessPage = lazyPick(() => import("./routes/access"), "AccessPage");
const WithholdingPage = lazy(() => import("./routes/withholding"));
const TodayPage = lazy(() => import("./routes/workflow/Today"));
const MyWorkPage = lazy(() => import("./routes/workflow/MyWork"));
const WorkflowSetupPage = lazy(() => import("./routes/workflow/Setup"));
const ExpenseClaimPage = lazy(() => import("./routes/finance/ExpenseClaim"));
const RemindersPage = lazy(() => import("./routes/workspace/RemindersPage"));
const ClosePage = lazy(() => import("./routes/close"));
const SelfServicePage = lazy(() => import("./routes/self-service"));

export const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      refetchOnWindowFocus: false,
      retry: false,
      staleTime: 60_000,
      gcTime: 30 * 60_000, // pages left and reopened within the half hour paint from cache, then revalidate
    },
  },
});

const rootRoute = createRootRoute({
  component: () => (
    <QueryClientProvider client={queryClient}>
      <ThemeProvider>
        <I18nProvider>
          <AuthGate>
            <ToastProvider>
              <DisplayModeProvider>
                <AppShell>
                  <Outlet />
                </AppShell>
              </DisplayModeProvider>
            </ToastProvider>
          </AuthGate>
        </I18nProvider>
      </ThemeProvider>
    </QueryClientProvider>
  ),
});

export const REGISTERED_ROUTE_PATHS = [
  "/",
  "/dashboard",
  "/chat",
  "/ai",
  "/notes",
  "/reminders",
  "/today",
  "/my-work",
  "/workflows",
  "/drive",
  "/meetings",
  "/learn",
  "/remote",
  "/data-factory",
  "/ocr",
  "/erp",
  "/clients",
  "/deals",
  "/crm",
  "/telesale",
  "/pos",
  "/appointments",
  "/clinic",
  "/clinic-charts",
  "/hospital",
  "/erp-suite",
  "/studio",
  "/finance",
  "/quotes",
  "/purchases",
  "/withholding",
  "/close",
  "/self-service",
  "/vendors",
  "/expenses",
  "/reports",
  "/inventory",
  "/products",
  "/warehouse",
  "/requisitions",
  "/hr",
  "/payroll",
  "/org-chart",
  "/planner",
  "/acl",
  "/settings",
  "/kb/manage",
  "/menu",
] as const;

const ROUTE_COMPONENTS: Record<(typeof REGISTERED_ROUTE_PATHS)[number], ComponentType> = {
  "/": DashboardPage,
  "/dashboard": DashboardPage,
  "/chat": ChatPage,
  "/ai": AiPage,
  "/notes": NotesPage,
  "/reminders": RemindersPage,
  "/today": TodayPage,
  "/my-work": MyWorkPage,
  "/workflows": WorkflowSetupPage,
  "/drive": DrivePage,
  "/meetings": MeetingsPage,
  "/learn": LearnPage,
  "/remote": RemoteControlPage,
  "/data-factory": DataFactoryRoutePage,
  "/ocr": OcrPage,
  "/erp": ErpHubPage,
  "/clients": ClientsPage,
  "/deals": DealsPage,
  "/crm": CrmPage,
  "/telesale": TelesalePage,
  "/pos": PosPage,
  "/appointments": AppointmentsPage,
  "/clinic": HospitalDeskPage,
  "/clinic-charts": ClinicChartsPage,
  "/hospital": HospitalPage,
  "/erp-suite": ErpSuitePage,
  "/studio": StudioPage,
  "/finance": FinancePage,
  "/quotes": QuotesPage,
  "/purchases": PurchasesPage,
  "/withholding": WithholdingPage,
  "/close": ClosePage,
  "/self-service": SelfServicePage,
  "/vendors": VendorsPage,
  "/expenses": ExpensesPage,
  "/reports": ReportsPage,
  "/inventory": InventoryPage,
  "/products": ProductsPage,
  "/warehouse": WarehousePage,
  "/requisitions": RequisitionsPage,
  "/hr": HrPage,
  "/payroll": PayrollPage,
  "/org-chart": OrgChartPage,
  "/planner": PlannerPage,
  "/acl": AccessPage,
  "/settings": SettingsPage,
  "/kb/manage": KbManagePage,
  "/menu": MenuPage,
};

const childRoutes = REGISTERED_ROUTE_PATHS.map((path) =>
  createRoute({
    getParentRoute: () => rootRoute,
    path,
    component: () => {
      // During a transition the URL can change before the outlet swaps its component.
      const Page = ROUTE_COMPONENTS[path];
      const access = useAccess();
      return (access.hospital || !HOSPITAL_PATHS.has(path)) && (access.legacy || access.canPath(path)) ? (
        <Suspense fallback={null}>
          <Page />
        </Suspense>
      ) : (
        <NoAccessPage />
      );
    },
  })
);

const citedNoteRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/notes/$noteId",
  component: () => {
    const { noteId } = useParams({ from: "/notes/$noteId" });
    return useAccess().canPath("/notes") ? (
      <Suspense fallback={null}>
        <CitedNote noteId={noteId} />
      </Suspense>
    ) : (
      <NoAccessPage />
    );
  },
});

// The expense link in a work item and in older notifications opens one claim.
const expenseClaimRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/expenses/$claimId",
  component: () => {
    const { claimId } = useParams({ from: "/expenses/$claimId" });
    return useAccess().canPath("/expenses") ? (
      <Suspense fallback={null}>
        <ExpenseClaimPage key={claimId} claimId={claimId} />
      </Suspense>
    ) : (
      <NoAccessPage />
    );
  },
});

// Pages merged into another one (the AI chat, the 3D office home); old links and bookmarks keep working.
const aliasRoutes = Object.entries(ROUTE_ALIASES).map(([path, to]) =>
  createRoute({
    getParentRoute: () => rootRoute,
    path,
    beforeLoad: ({ search }) => {
      throw redirect({ to, hash: path === "/network" ? "connect" : undefined, search: search as never, replace: true });
    },
  })
);

const routeTree = rootRoute.addChildren([...childRoutes, citedNoteRoute, expenseClaimRoute, ...aliasRoutes]);

export const router = createRouter({
  routeTree,
  defaultErrorComponent: RouteError,
});

declare module "@tanstack/react-router" {
  interface Register {
    router: typeof router;
  }
}
