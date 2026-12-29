'use client';

import { Shell } from '@/components/Shell';
import { Badge, DataTable, PageError, Panel } from '@/components/ui';
import { usePageData } from '@/hooks/usePageData';
import { fmtTs } from '@/lib/api';

type Audit = { ts: string; actor: string; action: string; detail: string };
type Resp = { store_ok: boolean; entries: Audit[] };

export default function AuditPage() {
  const { data, error } = usePageData<Resp>('/api/audit');
  return (
    <Shell>
      {error && <PageError msg={error} />}
      <Panel title="审计（登录/设置保存/配置下发/回放等操作留痕）"
        extra={data ? (data.store_ok ? <Badge kind="ok">ClickHouse 持久化</Badge> : <Badge kind="warn">内存环兑底（存储未连接）</Badge>) : undefined}>
        <DataTable cols={['时间', '操作者', '动作', '详情']} rows={(data?.entries || []).map((a) => [fmtTs(a.ts), a.actor, a.action, a.detail])} empty="暂无审计记录" />
      </Panel>
    </Shell>
  );
}