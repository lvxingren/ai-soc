'use client';

import { Shell } from '@/components/Shell';
import { Badge, DataTable, PageError, Panel } from '@/components/ui';
import { usePageData } from '@/hooks/usePageData';
import { fmtTs } from '@/lib/api';

type Alert = { id: string; signal: string; source: string; level: string; message: string; evidence_ids: string[]; ts: string };
type Resp = { store_ok: boolean; alerts: Alert[] };

export default function Alerts() {
  const { data, error } = usePageData<Resp>('/api/alerts');
  return (
    <Shell>
      {error && <PageError msg={error} />}
      {data && !data.store_ok && <div className="banner warn">存储未连接：展示内存告警环（最近 500 条），非持久化全量。</div>}
      <Panel title="告警">
        <DataTable
          cols={['时间', '信号', '源', '级别', '说明', '证据']}
          rows={(data?.alerts || []).map((a) => [
            fmtTs(a.ts), a.signal, a.source,
            <Badge kind={a.level === 'critical' ? 'bad' : a.level === 'warn' ? 'warn' : 'info'}>{a.level}</Badge>,
            a.message, (a.evidence_ids || []).join(', ') || '-',
          ])}
          empty="暂无告警"
        />
      </Panel>
    </Shell>
  );
}