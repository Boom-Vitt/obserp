import {
  Area,
  AreaChart,
  Bar,
  BarChart,
  CartesianGrid,
  Legend,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from "recharts";

export interface FinanceChartPoint {
  label: string;
  revenueBaht: number;
  expenseBaht: number;
}

const tooltipColors = {
  contentStyle: { backgroundColor: "var(--card)", color: "var(--ink)", borderColor: "var(--border)" },
  itemStyle: { color: "var(--ink)" },
};

export function formatCompactBaht(value: number): string {
  const abs = Math.abs(value);
  const sign = value < 0 ? "-" : "";
  const trim = (n: number) => n.toFixed(1).replace(/\.0$/, "");
  if (abs >= 1_000_000) return `${sign}${trim(abs / 1_000_000)}M`;
  if (abs >= 1_000) return `${sign}${trim(abs / 1_000)}k`;
  return `${sign}${abs}`;
}

export default function FinanceCharts({
  data,
  mode = "area",
  th = true,
}: {
  data: FinanceChartPoint[];
  mode?: "area" | "bar";
  th?: boolean;
}) {
  return (
    <div className="min-w-0 h-[clamp(220px,32vh,380px)] w-full">
      <ResponsiveContainer width="100%" height="100%">
        {mode === "bar" ? (
          <BarChart data={data} margin={{ top: 8, right: 12, left: 0, bottom: 0 }}>
            <CartesianGrid strokeDasharray="3 3" stroke="rgba(128,128,128,0.2)" />
            <XAxis dataKey="label" tick={{ fontSize: 12 }} />
            <YAxis tick={{ fontSize: 12 }} width={56} tickFormatter={formatCompactBaht} />
            <Tooltip {...tooltipColors} formatter={(value) =>
              typeof value === "number" && Number.isFinite(value) ? value.toLocaleString(th ? "th-TH" : "en-US") : "—"
            } />
            <Legend />
            <Bar
              dataKey="revenueBaht"
              name={th ? "ยอดแจ้งหนี้สุทธิ (บาท)" : "Net invoiced (THB)"}
              fill="#f28a3c"
              radius={[6, 6, 0, 0]}
            />
            <Bar
              dataKey="expenseBaht"
              name={th ? "ต้นทุนและค่าใช้จ่าย (บาท)" : "Recorded costs (THB)"}
              fill="#e8b84b"
              radius={[6, 6, 0, 0]}
            />
          </BarChart>
        ) : (
          <AreaChart data={data} margin={{ top: 8, right: 12, left: 0, bottom: 0 }}>
            <CartesianGrid strokeDasharray="3 3" stroke="rgba(128,128,128,0.2)" />
            <XAxis dataKey="label" tick={{ fontSize: 12 }} />
            <YAxis tick={{ fontSize: 12 }} width={56} tickFormatter={formatCompactBaht} />
            <Tooltip {...tooltipColors} />
            <Area
              type="monotone"
              dataKey="revenueBaht"
              name={th ? "รายรับ (บาท)" : "Revenue (THB)"}
              stroke="#f28a3c"
              fill="#f28a3c"
              fillOpacity={0.22}
              strokeWidth={2}
            />
            <Area
              type="monotone"
              dataKey="expenseBaht"
              name={th ? "รายจ่าย (บาท)" : "Expense (THB)"}
              stroke="#e8b84b"
              fill="#e8b84b"
              fillOpacity={0.16}
              strokeWidth={2}
            />
          </AreaChart>
        )}
      </ResponsiveContainer>
    </div>
  );
}
