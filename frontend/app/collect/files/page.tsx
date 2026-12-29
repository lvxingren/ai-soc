'use client';

import { Shell } from '@/components/Shell';
import { DataTable, PageError, Panel } from '@/components/ui';
import { usePageData } from '@/hooks/usePageData';
import { num } from '@/lib/api';

type Agent = { agent_id: string; files: Record<string, { inode: number; offset: number; lag_sec: number; read_err?: string }> };

export default function Files() {
  const { data, error } = usePageData<Agent[]>('/api/agents');
  const rows: React.ReactNode[][] = [];
  (data || []).forEach((a) => {
    Object.entries(a.files || {}).forEach(([f, p]) => {
      rows.push([a.agent_id, <span className="mono">{f}</span>, num(p.inode), num(p.offset), p.lag_sec?.toFixed(0) + 's', p.read_err || '-']);
    });
  });
  return (
    <Shell>
      {error && <PageError msg={error} />}
      <Panel title="文件断点（inode + offset，轮转/截断自动识别）">
        <DataTable cols={['Agent', '文件', 'inode', 'offset', '滞后', '读错误']} rows={rows} empty="尚无文件断点上报" />
      </Panel>
    </Shell>
  );
}