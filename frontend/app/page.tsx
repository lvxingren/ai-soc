'use client';

import { Shell } from '@/components/Shell';
import { Badge, Cards, DataTable, PageError, Panel } from '@/components/ui';
import { usePageData } from '@/hooks/usePageData';
import { fmtTs, num } from '@/lib/api';

type Stats = {
  store_ok: boolean; store_err: string; total?: number;
  clean_memory: { total: number; tuple_ok: number; mask_hits: number; dlq: number; by_format: Record<string, number> };
  clean?: { by_format: Record<string, number>; tuple_ok: number; total: number; mask_hits: number };
  sources?: Record<string, { Total: number; Block: number; Err: number; DLQ: number }>;
};
type Health = { store_ok: boolean; store_enabled: boolean; agents: number; kafka: { running: boolean; consumed: number; last_error: string }; server_time: string };
type Signals = { degraded: boolean; err: string; signals: { code: string; source: string; level: string; message: string; ts: string }[] };

export default function Overview() {
  const { data: s, error } = usePageData<Stats>('/api/stats');
  const { data: h } = usePageData<Health>('/api/health');
  const { data: sig } = usePageData<Signals>('/api/signals');
  const mem = s?.clean_memory;
  const cl = s?.clean;
  return (
    <Shell>
      {error && <PageError msg={error} />}
      {s && !s.store_ok && <div className="banner warn">存储未连接：以下清洗计数为平台内存事实计数；入库统计待 ClickHouse 配置后实查。</div>}
      <Cards items={[
        { label: '在线 Agent', value: num(h?.agents), tone: (h?.agents || 0) > 0 ? 'ok' : 'warn' },
        { label: '清洗事件（内存）', value: num(mem?.total) },
        { label: '五元组完整', value: num(cl ? cl.tuple_ok : mem?.tuple_ok), tone: 'ok' },
        { label: '死信', value: num(cl ? undefined : mem?.dlq), tone: (mem?.dlq || 0) > 0 ? 'bad' : undefined },
        { label: '入库事件（实查）', value: s?.store_ok ? num(s?.total) : '—', tone: s?.store_ok ? 'ok' : 'warn' },
        { label: 'Kafka 消费', value: h?.kafka?.running ? num(h.kafka.consumed) : '未启用' },
      ]} />
      <Panel title="源速率（ClickHouse 实查；未连接时为空）">
        <DataTable
          cols={['源', '总量', '拦截', '设备自报异常', '死信']}
          rows={Object.entries(s?.sources || {}).map(([k, v]) => [k, num(v.Total), num(v.Block), num(v.Err), num(v.DLQ)])}
          empty="存储未连接或窗口内无数据"
        />
      </Panel>
      <Panel title="实时失效信号" extra={sig?.degraded ? <Badge kind="warn">检测降级：{sig.err}</Badge> : <Badge kind="ok">检测运行中</Badge>}>
        <DataTable
          cols={['时间', '信号', '源', '级别', '说明']}
          rows={(sig?.signals || []).slice(0, 20).map((x) => [fmtTs(x.ts), x.code, x.source, x.level, x.message])}
          empty="当前无失效信号"
        />
      </Panel>
    </Shell>
  );
}