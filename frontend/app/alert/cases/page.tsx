'use client';

import { Shell } from '@/components/Shell';
import { Badge, DataTable, PageError, Panel } from '@/components/ui';
import { usePageData } from '@/hooks/usePageData';
import { fmtTs } from '@/lib/api';

type Verdict = { tier: string; score: number; reasons: string[]; evidence_ids: string[] };
type Case = { id: string; src_ip: string; dst_host: string; uri: string; updated_at: string; status: string; current: Verdict | null; event_ids: string[] };

const TIER: Record<string, 'ok' | 'warn' | 'bad' | 'info'> = {
  '已拦截': 'ok', '试探扫描': 'info', '尝试未落地': 'warn', '疑似成功': 'bad', '确认成功': 'bad',
};

export default function Cases() {
  const { data, error } = usePageData<Case[]>('/api/cases');
  return (
    <Shell>
      {error && <PageError msg={error} />}
      <Panel title="案件（五档判定，跨层证据累积）">
        <DataTable
          cols={['更新时间', '源IP', '目标', 'URI', '当前判定', '分值', '理由', '证据数']}
          rows={(data || []).map((c) => [
            fmtTs(c.updated_at), <span className="mono">{c.src_ip}</span>, c.dst_host, <span className="mono">{c.uri}</span>,
            c.current ? <Badge kind={TIER[c.current.tier] || 'info'}>{c.current.tier}</Badge> : '-',
            c.current?.score ?? '-', (c.current?.reasons || []).join('；') || '-', c.event_ids?.length || 0,
          ])}
          empty="暂无案件（需真实清洗事件驱动）"
        />
      </Panel>
    </Shell>
  );
}