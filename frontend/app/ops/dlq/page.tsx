'use client';

import { useState } from 'react';
import { Shell } from '@/components/Shell';
import { Badge, Button, DataTable, PageError, Panel } from '@/components/ui';
import { usePageData } from '@/hooks/usePageData';
import { fmtTs, post } from '@/lib/api';

type DLQ = { id: string; agent_id: string; source: string; file: string; offset: number; raw: string; stage: string; err: string; ts: string; replayed: boolean };

export default function DLQPage() {
  const { data, error, reload } = usePageData<DLQ[]>('/api/dlq');
  const [msg, setMsg] = useState('');
  const replay = async (id: string) => {
    setMsg('');
    try {
      await post('/api/dlq/' + id + '/replay', {});
      setMsg('回放成功：' + id);
      reload();
    } catch (e) {
      setMsg('回放失败：' + (e as Error).message);
    }
  };
  return (
    <Shell>
      {error && <PageError msg={error} />}
      {msg && <div className={'banner ' + (msg.startsWith('回放失败') ? 'bad' : 'warn')}>{msg}</div>}
      <Panel title="死信（清洗失败留痕，可回放）">
        <DataTable
          cols={['时间', 'agent/源', '文件:offset', '阶段', '错误', '状态', '操作']}
          rows={(data || []).map((d) => [
            fmtTs(d.ts), d.agent_id + '/' + d.source, <span className="mono">{d.file}:{d.offset}</span>,
            d.stage, d.err,
            d.replayed ? <Badge kind="ok">已回放</Badge> : <Badge kind="warn">待回放</Badge>,
            d.replayed ? '-' : <Button onClick={() => replay(d.id)}>回放</Button>,
          ])}
          empty="暂无死信"
        />
      </Panel>
    </Shell>
  );
}