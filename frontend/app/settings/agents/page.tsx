'use client';

import { useState } from 'react';
import { Shell } from '@/components/Shell';
import { Badge, Button, DataTable, Field, PageError, Panel } from '@/components/ui';
import { usePageData } from '@/hooks/usePageData';
import { fmtTs, post } from '@/lib/api';

type Src = { name: string; layer: string; paths: string[]; dirs: string[]; from_beginning: boolean };
type AC = { agent_id: string; sources: Src[]; batch_size: number; flush_interval: string; poll_interval: string; heartbeat_interval: string; updated_at: string };
type Agent = { agent_id: string; hostname: string; last_beat: string; spool: number };
type Resp = { configs: AC[]; agents: Agent[] };

const emptySrc = (): Src => ({ name: '', layer: 'host', paths: [], dirs: [], from_beginning: false });

export default function AgentSettings() {
  const { data, error, reload } = usePageData<Resp>('/api/agent/configs', 8000);
  const [id, setId] = useState('');
  const [srcs, setSrcs] = useState<Src[]>([emptySrc()]);
  const [batch, setBatch] = useState('500');
  const [flush, setFlush] = useState('2s');
  const [poll, setPoll] = useState('1s');
  const [hb, setHb] = useState('10s');
  const [msg, setMsg] = useState('');
  const load = (ac: AC) => {
    setId(ac.agent_id);
    setSrcs(ac.sources.length ? ac.sources : [emptySrc()]);
    setBatch(String(ac.batch_size || 500));
    setFlush(ac.flush_interval || '2s');
    setPoll(ac.poll_interval || '1s');
    setHb(ac.heartbeat_interval || '10s');
  };
  const save = async () => {
    setMsg('');
    try {
      const body: AC = {
        agent_id: id.trim(),
        sources: srcs.filter((s) => s.name && (s.paths.length || s.dirs.length)),
        batch_size: Number(batch) || 500,
        flush_interval: flush, poll_interval: poll, heartbeat_interval: hb,
        updated_at: new Date().toISOString(),
      };
      await post('/api/agent/config', body);
      setMsg('已保存下发：agent 将在 15s 内拉取并热应用（采集源/批量/间隔）');
      reload();
    } catch (e) {
      setMsg('保存失败：' + (e as Error).message);
    }
  };
  const setSrc = (i: number, patch: Partial<Src>) => setSrcs((old) => old.map((s, j) => (j === i ? { ...s, ...patch } : s)));
  const lines = (v: string) => v.split('\n').map((s) => s.trim()).filter(Boolean);
  return (
    <Shell>
      {error && <PageError msg={error} />}
      <Panel title="已注册 Agent（心跳事实）">
        <DataTable
          cols={['Agent', '主机', '最近心跳', 'spool', '平台配置', '']}
          rows={(data?.agents || []).map((a) => {
            const ac = (data?.configs || []).find((c) => c.agent_id === a.agent_id);
            return [a.agent_id, a.hostname, fmtTs(a.last_beat), a.spool, ac ? <Badge kind="ok">已下发 {fmtTs(ac.updated_at)}</Badge> : <Badge kind="warn">沿用本地</Badge>, <Button onClick={() => ac && load(ac)}>编辑</Button>];
          })}
          empty="尚无 agent 心跳"
        />
      </Panel>
      <Panel title="配置编辑器（保存后 agent 15s 内热应用；本地 platform/token/spool 不变）">
        <div className="row">
          <Field label="agent_id"><input value={id} onChange={(e) => setId(e.target.value)} placeholder="demo-host" /></Field>
          <Field label="批量"><input value={batch} onChange={(e) => setBatch(e.target.value)} style={{ width: 90 }} /></Field>
          <Field label="flush 间隔"><input value={flush} onChange={(e) => setFlush(e.target.value)} style={{ width: 90 }} /></Field>
          <Field label="poll 间隔"><input value={poll} onChange={(e) => setPoll(e.target.value)} style={{ width: 90 }} /></Field>
          <Field label="心跳间隔"><input value={hb} onChange={(e) => setHb(e.target.value)} style={{ width: 90 }} /></Field>
        </div>
        {srcs.map((s, i) => (
          <Panel key={i} title={`采集源 #${i + 1}`} extra={<Button onClick={() => setSrcs((old) => old.filter((_, j) => j !== i))}>移除</Button>}>
            <div className="grid2">
              <Field label="源名（入库 source）"><input value={s.name} onChange={(e) => setSrc(i, { name: e.target.value })} placeholder="nginx-prod" /></Field>
              <Field label="层位"><select value={s.layer} onChange={(e) => setSrc(i, { layer: e.target.value })}><option>waf</option><option>host</option><option>net</option><option>app</option></select></Field>
              <Field label="文件路径（每行一个，支持 glob）"><textarea rows={3} value={s.paths.join('\n')} onChange={(e) => setSrc(i, { paths: lines(e.target.value) })} placeholder="/var/log/nginx/access.log" /></Field>
              <Field label="采集目录（每行一个，递归）"><textarea rows={3} value={s.dirs.join('\n')} onChange={(e) => setSrc(i, { dirs: lines(e.target.value) })} placeholder="/var/log/app" /></Field>
              <Field label="首次从头读"><input type="checkbox" checked={s.from_beginning} onChange={(e) => setSrc(i, { from_beginning: e.target.checked })} /></Field>
            </div>
          </Panel>
        ))}
        <div className="row">
          <Button onClick={() => setSrcs((old) => [...old, emptySrc()])}>+ 添加采集源</Button>
          <Button kind="primary" onClick={save} disabled={!id.trim()}>保存并下发</Button>
        </div>
        {msg && <div className={'banner ' + (msg.startsWith('保存失败') ? 'bad' : 'warn')} style={{ marginTop: 12 }}>{msg}</div>}
      </Panel>
      <Panel title="已下发配置">
        <DataTable
          cols={['agent', '源数', '批量', 'flush', '更新时间', '']}
          rows={(data?.configs || []).map((c) => [c.agent_id, c.sources.length, c.batch_size, c.flush_interval, fmtTs(c.updated_at), <Button onClick={() => load(c)}>编辑</Button>])}
          empty="尚未下发任何 agent 配置"
        />
      </Panel>
    </Shell>
  );
}