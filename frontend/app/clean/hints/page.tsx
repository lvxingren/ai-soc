'use client';

import { Shell } from '@/components/Shell';
import { DataTable, PageError, Panel } from '@/components/ui';
import { usePageData } from '@/hooks/usePageData';
import { num } from '@/lib/api';

type Ev = { event_id: string; tuple5: string; tuple5_hint: string; source: string };
type Resp = { events: Ev[] };

export default function Hints() {
  const { data, error } = usePageData<Resp>('/api/events?limit=500');
  const agg: Record<string, number> = {};
  (data?.events || []).forEach((e) => {
    const k = e.tuple5_hint || '(无提示)';
    agg[k] = (agg[k] || 0) + 1;
  });
  return (
    <Shell>
      {error && <PageError msg={error} />}
      <Panel title="五元组提示聚合（最近 500 条事件实查）">
        <DataTable
          cols={['提示', '条数']}
          rows={Object.entries(agg).sort((a, b) => b[1] - a[1]).map(([k, v]) => [k, num(v)])}
          empty="存储未连接或窗口内无事件"
        />
      </Panel>
      <Panel title="样例（tuple5 单字段 + 提示）">
        <DataTable
          cols={['event_id', '源', 'tuple5', '提示']}
          rows={(data?.events || []).slice(0, 30).map((e) => [<span className="mono">{e.event_id}</span>, e.source, <span className="mono">{e.tuple5}</span>, e.tuple5_hint])}
        />
      </Panel>
    </Shell>
  );
}