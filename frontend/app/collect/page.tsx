'use client';

import { Shell } from '@/components/Shell';
import { Badge, DataTable, PageError, Panel } from '@/components/ui';
import { usePageData } from '@/hooks/usePageData';
import { fmtTs, num } from '@/lib/api';

type Agent = {
  agent_id: string; hostname: string; version: string; last_beat: string;
  spool: number; sent: number; dropped: number; last_error: string;
  files: Record<string, { inode: number; offset: number; lag_sec: number; read_err?: string }>;
};

export default function Collect() {
  const { data, error } = usePageData<Agent[]>('/api/agents');
  return (
    <Shell>
      {error && <PageError msg={error} />}
      <Panel title="Agent 注册表（心跳事实）">
        <DataTable
          cols={['Agent', '主机', '版本', '最近心跳', '已发送', 'spool 积压', '丢弃', '最近错误']}
          rows={(data || []).map((a) => [
            a.agent_id, a.hostname, a.version, fmtTs(a.last_beat), num(a.sent),
            a.spool > 0 ? <Badge kind="warn">{a.spool}</Badge> : 0,
            a.dropped > 0 ? <Badge kind="bad">{a.dropped}</Badge> : 0,
            a.last_error || '-',
          ])}
          empty="尚无 agent 心跳。部署 ai-soc-agent 并配置 platform 指向本平台。"
        />
      </Panel>
      <Panel title="说明">
        <div className="muted">
          agent 为独立二进制：采集目录/路径/层位由本地 agent.json 或平台「设置 → Agent 配置」下发（15s 内热应用）。
          平台断联时批次落本地 spool，恢复后按序补传；spool 积压与丢弃计数如实上报。
        </div>
      </Panel>
    </Shell>
  );
}