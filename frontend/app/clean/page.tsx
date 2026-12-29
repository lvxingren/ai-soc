'use client';

import { Shell } from '@/components/Shell';
import { Cards, DataTable, PageError, Panel } from '@/components/ui';
import { usePageData } from '@/hooks/usePageData';
import { num } from '@/lib/api';

type Stats = {
  store_ok: boolean;
  clean_memory: { total: number; tuple_ok: number; mask_hits: number; dlq: number; by_format: Record<string, number> };
  clean?: { by_format: Record<string, number>; tuple_ok: number; total: number; mask_hits: number };
};

export default function Clean() {
  const { data: s, error } = usePageData<Stats>('/api/stats');
  const mem = s?.clean_memory;
  const cl = s?.clean;
  const fmts = cl?.by_format || mem?.by_format || {};
  const total = cl?.total ?? mem?.total ?? 0;
  const tupleOK = cl?.tuple_ok ?? mem?.tuple_ok ?? 0;
  return (
    <Shell>
      {error && <PageError msg={error} />}
      <div className="banner warn">
        口径：{s?.store_ok ? 'ClickHouse SQL 实查（窗口内）' : '平台内存计数（存储未连接）'}。五元组单字段 tuple5 = src:port&gt;dst:port/proto，缺项以 ? 占位并附提示。
      </div>
      <Cards items={[
        { label: '清洗总量', value: num(total) },
        { label: '五元组完整', value: num(tupleOK), tone: 'ok' },
        { label: '完整率', value: total ? ((tupleOK / total) * 100).toFixed(1) + '%' : '—' },
        { label: '脱敏命中', value: num(cl?.mask_hits ?? mem?.mask_hits) },
        { label: '死信（内存）', value: num(mem?.dlq), tone: (mem?.dlq || 0) > 0 ? 'bad' : undefined },
      ]} />
      <Panel title="格式识别分布">
        <DataTable cols={['格式', '条数', '占比']} rows={Object.entries(fmts).map(([k, v]) => [k, num(v), total ? ((v / total) * 100).toFixed(1) + '%' : '—'])} empty="尚无清洗记录" />
      </Panel>
    </Shell>
  );
}