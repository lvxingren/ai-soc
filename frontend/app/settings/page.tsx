'use client';

import { useState, type FormEvent } from 'react';
import { Shell } from '@/components/Shell';
import { Badge, Button, DataTable, Field, PageError, PageLoading, Panel } from '@/components/ui';
import { usePageData } from '@/hooks/usePageData';
import { del, post } from '@/lib/api';

type Cfg = {
  clickhouse: { url: string; database: string; username: string; password: string; timeout_sec: number };
  kafka: { enabled: boolean; brokers: string[]; topic: string; group_id: string; start_offset: string };
  detect: { silence_window: string; parse_drop_pp: number; block_drop_pp: number; cross_window: string; error_spike_ratio: number; tick_period: string; baseline_window: string };
  query: { default_range: string; max_range: string; max_limit: number };
  ingest: { token: string; max_batch: number };
  auth: { enabled: boolean; session_ttl: string };
  appearance: { theme: string; accent: string };
  retention_days: number;
};
type Resp = { config: Cfg; password_set: boolean; config_path: string; kafka: { running: boolean; consumed: number; last_error: string } };

const TABS = [
  { key: 'ch', label: 'ClickHouse 存储' },
  { key: 'kafka', label: 'Kafka 消费' },
  { key: 'detect', label: '检测阈值' },
  { key: 'query', label: '查询与保留' },
  { key: 'ingest', label: '接收鉴权' },
  { key: 'appearance', label: '外观黑白' },
  { key: 'auth', label: '认证与账号' },
];

const ACCENTS = [
  { v: '#35c28f', label: '绿（默认）' },
  { v: '#5aa2ff', label: '蓝' },
  { v: '#f0a03c', label: '琥珀' },
  { v: '#c678dd', label: '紫' },
  { v: '#e5534b', label: '红' },
];

// 分面板独立保存互不覆盖（照 easm /api/settings 部分更新契约）。
export default function Settings() {
  const { data, error, reload } = usePageData<Resp>('/api/settings', 8000);
  const [tab, setTab] = useState('ch');
  const [toast, setToast] = useState<{ msg: string; bad: boolean } | null>(null);
  const save = async (body: unknown, label: string) => {
    try {
      const r = await post<{ saved_to: string }>('/api/settings', body);
      setToast({ msg: label + ' 已保存并热应用' + (r.saved_to ? '（落盘 ' + r.saved_to + '）' : '（仅内存，未指定配置文件）'), bad: false });
      reload();
    } catch (e) {
      setToast({ msg: label + ' 保存失败：' + (e as Error).message, bad: true });
    }
    setTimeout(() => setToast(null), 4000);
  };
  const fd = (e: FormEvent<HTMLFormElement>) => new FormData(e.currentTarget);
  const numOr = (v: FormDataEntryValue | null, d: number) => (v === null || v === '' ? d : Number(v));

  if (error) return <Shell><PageError msg={error} /></Shell>;
  if (!data) return <Shell><PageLoading /></Shell>;
  const c = data.config;
  return (
    <Shell>
      <div className="tabs">
        {TABS.map((t) => <button key={t.key} className={tab === t.key ? 'on' : ''} onClick={() => setTab(t.key)}>{t.label}</button>)}
      </div>
      {tab === 'ch' && (
        <Panel title="ClickHouse 存储（保存即热重连，无需重启）">
          <form onSubmit={(e) => {
            e.preventDefault();
            const f = fd(e);
            save({ clickhouse: { url: String(f.get('url') || ''), database: String(f.get('database') || ''), username: String(f.get('username') || ''), password: String(f.get('password') || ''), timeout_sec: numOr(f.get('timeout_sec'), 10) } }, 'ClickHouse');
          }}>
            <div className="grid2">
              <Field label="HTTP 地址" help="如 http://10.0.0.5:8123；留空=不入库（诚实降级）"><input name="url" defaultValue={c.clickhouse.url} placeholder="http://host:8123" /></Field>
              <Field label="数据库"><input name="database" defaultValue={c.clickhouse.database} /></Field>
              <Field label="用户名"><input name="username" defaultValue={c.clickhouse.username} /></Field>
              <Field label="密码" help={data.password_set ? '已设置；留空保存=保留原密码' : '未设置'}><input name="password" type="password" defaultValue="" autoComplete="new-password" /></Field>
              <Field label="超时(秒)"><input name="timeout_sec" type="number" defaultValue={c.clickhouse.timeout_sec} /></Field>
            </div>
            <Button kind="primary">保存 ClickHouse</Button>
          </form>
        </Panel>
      )}
      {tab === 'kafka' && (
        <Panel title="Kafka 消费通道（既有日志管道 → topic → 直接清洗入库）" extra={data.kafka.running ? <Badge kind="ok">消费中 {data.kafka.consumed}</Badge> : <Badge kind="warn">未运行</Badge>}>
          {data.kafka.last_error && <div className="banner bad">Kafka：{data.kafka.last_error}</div>}
          <form onSubmit={(e) => {
            e.preventDefault();
            const f = fd(e);
            save({ kafka: { enabled: f.get('enabled') === 'on', brokers: String(f.get('brokers') || '').split(',').map((s) => s.trim()).filter(Boolean), topic: String(f.get('topic') || ''), group_id: String(f.get('group_id') || ''), start_offset: String(f.get('start_offset') || 'newest') } }, 'Kafka');
          }}>
            <div className="grid2">
              <Field label="启用"><input name="enabled" type="checkbox" defaultChecked={c.kafka.enabled} /></Field>
              <Field label="brokers（逗号分隔）"><input name="brokers" defaultValue={c.kafka.brokers.join(',')} placeholder="10.0.0.6:9092,10.0.0.7:9092" /></Field>
              <Field label="topic"><input name="topic" defaultValue={c.kafka.topic} /></Field>
              <Field label="group_id"><input name="group_id" defaultValue={c.kafka.group_id} /></Field>
              <Field label="起始 offset"><select name="start_offset" defaultValue={c.kafka.start_offset}><option value="newest">newest</option><option value="oldest">oldest</option></select></Field>
            </div>
            <div className="muted" style={{ marginBottom: 10 }}>消息协议：{'{"agent_id","records":[{source,layer,file,offset,raw}]}'} 或单条同字段；入库失败不 commit，恢复后重投。</div>
            <Button kind="primary">保存 Kafka</Button>
          </form>
        </Panel>
      )}
      {tab === 'detect' && (
        <Panel title="检测阈值（保存即热更新）">
          <form onSubmit={(e) => {
            e.preventDefault();
            const f = fd(e);
            save({ detect: { silence_window: String(f.get('silence_window') || ''), parse_drop_pp: numOr(f.get('parse_drop_pp'), 20), block_drop_pp: numOr(f.get('block_drop_pp'), 30), cross_window: String(f.get('cross_window') || ''), error_spike_ratio: numOr(f.get('error_spike_ratio'), 5), tick_period: String(f.get('tick_period') || ''), baseline_window: String(f.get('baseline_window') || '') } }, '检测阈值');
          }}>
            <div className="grid2">
              <Field label="S1 断流窗口"><input name="silence_window" defaultValue={c.detect.silence_window} /></Field>
              <Field label="S2 解析降幅(pp)"><input name="parse_drop_pp" type="number" defaultValue={c.detect.parse_drop_pp} /></Field>
              <Field label="S3 拦截降幅(pp)"><input name="block_drop_pp" type="number" defaultValue={c.detect.block_drop_pp} /></Field>
              <Field label="S4 交叉窗口"><input name="cross_window" defaultValue={c.detect.cross_window} /></Field>
              <Field label="S5 异常倍率"><input name="error_spike_ratio" type="number" defaultValue={c.detect.error_spike_ratio} /></Field>
              <Field label="巡检周期"><input name="tick_period" defaultValue={c.detect.tick_period} /></Field>
              <Field label="基线窗口"><input name="baseline_window" defaultValue={c.detect.baseline_window} /></Field>
            </div>
            <Button kind="primary">保存检测阈值</Button>
          </form>
        </Panel>
      )}
      {tab === 'query' && (
        <Panel title="查询与保留">
          <form onSubmit={(e) => {
            e.preventDefault();
            const f = fd(e);
            save({ query: { default_range: String(f.get('default_range') || ''), max_range: String(f.get('max_range') || ''), max_limit: numOr(f.get('max_limit'), 500) }, retention_days: numOr(f.get('retention_days'), 90) }, '查询与保留');
          }}>
            <div className="grid2">
              <Field label="默认窗口"><input name="default_range" defaultValue={c.query.default_range} /></Field>
              <Field label="最大窗口"><input name="max_range" defaultValue={c.query.max_range} /></Field>
              <Field label="单页上限"><input name="max_limit" type="number" defaultValue={c.query.max_limit} /></Field>
              <Field label="保留天数（TTL）"><input name="retention_days" type="number" defaultValue={c.retention_days} /></Field>
            </div>
            <Button kind="primary">保存查询与保留</Button>
          </form>
        </Panel>
      )}
      {tab === 'ingest' && (
        <Panel title="接收鉴权与批量">
          <form onSubmit={(e) => {
            e.preventDefault();
            const f = fd(e);
            save({ ingest: { token: String(f.get('token') || ''), max_batch: numOr(f.get('max_batch'), 2000) } }, '接收鉴权');
          }}>
            <div className="grid2">
              <Field label="agent token" help="留空=不校验（内网演示）"><input name="token" defaultValue={c.ingest.token} /></Field>
              <Field label="单批上限"><input name="max_batch" type="number" defaultValue={c.ingest.max_batch} /></Field>
            </div>
            <Button kind="primary">保存接收鉴权</Button>
          </form>
        </Panel>
      )}
      {tab === 'appearance' && (
        <Panel title="外观：黑/白主题与强调色（配置默认；顶栏可即时切换，本地优先）">
          <form onSubmit={(e) => {
            e.preventDefault();
            const f = fd(e);
            save({ appearance: { theme: String(f.get('theme')), accent: String(f.get('accent')) } }, '外观');
          }}>
            <div className="grid2">
              <Field label="默认主题" help="顶栏切换仅存本地浏览器；此处为全平台默认">
                <select name="theme" defaultValue={c.appearance.theme}>
                  <option value="dark">黑（dark）</option>
                  <option value="light">白（light）</option>
                </select>
              </Field>
              <Field label="强调色">
                <select name="accent" defaultValue={c.appearance.accent}>
                  {ACCENTS.map((a) => <option key={a.v} value={a.v}>{a.label} {a.v}</option>)}
                </select>
              </Field>
            </div>
            <Button kind="primary">保存外观</Button>
          </form>
        </Panel>
      )}
      {tab === 'auth' && (
        <>
          <Panel title="控制台认证（easm 惯例：PBKDF2 口令 + 会话 cookie）">
            <form onSubmit={(e) => {
              e.preventDefault();
              const f = fd(e);
              save({ auth: { enabled: f.get('enabled') === 'on', session_ttl: String(f.get('session_ttl') || '12h') } }, '认证');
            }}>
              <div className="grid2">
                <Field label="启用登录认证" help="关闭=内网演示口径（控制台免登录）；agent 通道始终走 token">
                  <label className="inline"><input type="checkbox" name="enabled" defaultChecked={c.auth.enabled} /> 启用</label>
                </Field>
                <Field label="会话时长"><input name="session_ttl" defaultValue={c.auth.session_ttl} /></Field>
              </div>
              <Button kind="primary">保存认证</Button>
            </form>
          </Panel>
          <UsersPanel />
        </>
      )}
      <div className="muted">配置文件：{data.config_path || '(未指定，仅内存生效)'}；保存写盘采用 tmp+rename 原子写。</div>
      {toast && <div className={'toast' + (toast.bad ? ' bad' : '')}>{toast.msg}</div>}
    </Shell>
  );
}

// 账号管理（仅 admin 可见可操作；后端 403 兜底）。
function UsersPanel() {
  const { data, error, reload } = usePageData<{ users: { username: string; role: string; enabled: boolean; created_at: string; last_login: string }[] }>('/api/users', 10000);
  const [msg, setMsg] = useState('');
  const [bad, setBad] = useState(false);
  const flash = (m: string, b: boolean) => { setMsg(m); setBad(b); setTimeout(() => setMsg(''), 4000); };
  return (
    <Panel title="控制台账号（新建/改密同表单：用户名已存在即更新）">
      {error && <PageError msg={error} />}
      <form className="grid3" onSubmit={async (e) => {
        e.preventDefault();
        const f = new FormData(e.currentTarget);
        try {
          await post('/api/users', { username: String(f.get('username') || ''), password: String(f.get('password') || ''), role: String(f.get('role') || 'operator') });
          flash('账号已保存', false);
          (e.target as HTMLFormElement).reset();
          reload();
        } catch (ex) { flash((ex as Error).message, true); }
      }}>
        <Field label="用户名"><input name="username" required /></Field>
        <Field label="口令（≥8 位）"><input name="password" type="password" required minLength={8} /></Field>
        <Field label="角色">
          <select name="role"><option value="operator">operator</option><option value="admin">admin</option></select>
        </Field>
        <Button kind="primary">保存账号</Button>
      </form>
      {msg && <div className={'banner ' + (bad ? 'bad' : 'ok')}>{msg}</div>}
      <DataTable cols={['用户名', '角色', '创建时间', '最后登录', '操作']} rows={(data?.users || []).map((u) => [
        u.username, u.role, u.created_at?.replace('T', ' ').slice(0, 19) || '-', u.last_login?.replace('T', ' ').slice(0, 19) || '从未',
        <button key="d" className="btn" onClick={async () => {
          try { await del('/api/users/' + encodeURIComponent(u.username)); flash('已删除 ' + u.username, false); reload(); }
          catch (ex) { flash((ex as Error).message, true); }
        }}>删除</button>,
      ])} empty="暂无账号" />
    </Panel>
  );
}