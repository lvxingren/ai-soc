'use client';

import { useState } from 'react';
import { Shell } from '@/components/Shell';
import { Button, DataTable, Field, PageError, Panel } from '@/components/ui';
import { api, fmtTs } from '@/lib/api';

type Ev = {
  event_id: string; ts: string; source: string; layer: string; tuple5: string; tuple5_hint: string;
  uri: string; method: string; status: number; bytes: number; action: string; class: string; format: string; raw: string;
};
type Resp = { events: Ev[]; from: string; to: string; limit: number };

export default function Query() {
  const [source, setSource] = useState('');
  const [tuple5, setTuple5] = useState('');
  const [cls, setCls] = useState('');
  const [hours, setHours] = useState('24');
  const [data, setData] = useState<Resp | null>(null);
  const [err, setErr] = useState('');
  const [sel, setSel] = useState<Ev | null>(null);
  const doQuery = async () => {
    setErr('');
    try {
      const q = new URLSearchParams({ hours, limit: '500' });
      if (source) q.set('source', source);
      if (tuple5) q.set('tuple5', tuple5);
      if (cls) q.set('class', cls);
      setData(await api<Resp>('/api/events?' + q.toString()));
    } catch (e) {
      setErr((e as Error).message);
    }
  };
  return (
    <Shell>
      <Panel title="检索条件（默认 24h，上限 720h / 500 条）">
        <div className="row">
          <Field label="源"><input value={source} onChange={(e) => setSource(e.target.value)} placeholder="waf-demo" /></Field>
          <Field label="tuple5 子串"><input value={tuple5} onChange={(e) => setTuple5(e.target.value)} placeholder="10.0.0.9:443" /></Field>
          <Field label="类别"><select value={cls} onChange={(e) => setCls(e.target.value)}><option value="">全部</option><option>injection</option><option>scan</option><option>brute</option><option>device_error</option><option>normal</option></select></Field>
          <Field label="窗口(h)"><input value={hours} onChange={(e) => setHours(e.target.value)} style={{ width: 80 }} /></Field>
          <Button kind="primary" onClick={doQuery}>查询</Button>
        </div>
      </Panel>
      {err && <PageError msg={err} />}
      <Panel title={`事件（${data?.events?.length ?? 0} 条）`}>
        <DataTable
          cols={['时间', '源/层', 'tuple5', 'URI', '状态', '动作', '类别', '']}
          rows={(data?.events || []).map((e) => [
            fmtTs(e.ts), e.source + '/' + e.layer, <span className="mono">{e.tuple5}</span>,
            <span className="mono">{e.method} {e.uri}</span>, e.status, e.action, e.class,
            <Button onClick={() => setSel(e)}>详情</Button>,
          ])}
          empty="无匹配事件（存储未连接时亦为空）"
        />
      </Panel>
      {sel && (
        <Panel title={`事件 ${sel.event_id} 详情`} extra={<Button onClick={() => setSel(null)}>关闭</Button>}>
          <div className="grid2">
            <Field label="tuple5（单字段）"><span className="mono">{sel.tuple5}</span></Field>
            <Field label="五元组提示"><span>{sel.tuple5_hint}</span></Field>
            <Field label="格式 / 类别"><span>{sel.format} / {sel.class}</span></Field>
            <Field label="字节 / 动作"><span>{sel.bytes} / {sel.action}</span></Field>
          </div>
          <Field label="原始日志（脱敏后）"><pre className="raw">{sel.raw}</pre></Field>
        </Panel>
      )}
    </Shell>
  );
}