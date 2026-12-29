'use client';

import { Shell } from '@/components/Shell';
import { Badge, DataTable, PageError, Panel } from '@/components/ui';
import { usePageData } from '@/hooks/usePageData';
import { fmtTs } from '@/lib/api';

type Sig = { code: string; source: string; level: string; message: string; evidence: string[]; ts: string };
type Resp = { degraded: boolean; err: string; signals: Sig[]; alerts: { id: string; signal: string; source: string; level: string; message: string; ts: string }[] };

export default function Detect() {
  const { data, error } = usePageData<Resp>('/api/signals');
  return (
    <Shell>
      {error && <PageError msg={error} />}
      {data?.degraded && <div className="banner warn">检测降级：{data.err} —— 存储故障期间暂停判定，不把存储故障误报为设备失效。</div>}
      <Panel title="实时信号（S1-S5）">
        <DataTable
          cols={['时间', '信号', '源', '级别', '说明', '证据数']}
          rows={(data?.signals || []).map((s) => [fmtTs(s.ts), <Badge kind={s.level === 'critical' ? 'bad' : 'warn'}>{s.code}</Badge>, s.source, s.level, s.message, s.evidence?.length || 0])}
          empty="当前无失效信号"
        />
      </Panel>
      <Panel title="最近告警（含判定告警）">
        <DataTable
          cols={['时间', '信号', '源', '级别', '说明']}
          rows={(data?.alerts || []).slice(0, 50).map((a) => [fmtTs(a.ts), a.signal, a.source, a.level, a.message])}
          empty="暂无告警"
        />
      </Panel>
    </Shell>
  );
}