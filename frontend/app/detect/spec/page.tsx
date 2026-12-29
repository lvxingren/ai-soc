'use client';

import { Shell } from '@/components/Shell';
import { DataTable, Panel } from '@/components/ui';

const SPEC = [
  ['S1', '断流', '源末次事件距今 > silence_window（默认 5m）', '内存 lastSeen（ingest 成功喂入）'],
  ['S2', '清洗突变', '解析成功率（入库/(入库+死信)）较基线窗口降幅 > parse_drop_pp', 'ClickHouse 双窗实查'],
  ['S3', '拦截失效', 'block 占比较基线降幅 > block_drop_pp（基线样本 > 20）', 'ClickHouse 双窗实查'],
  ['S4', '双源矛盾', '同 tuple5 窗口内 WAF block 与后端 2xx 并存', 'CrossCheck 双证据'],
  ['S5', '设备自报异常', 'device_error 占比较基线倍率 ≥ error_spike_ratio', 'ClickHouse 双窗实查'],
];

export default function Spec() {
  return (
    <Shell>
      <Panel title="信号口径（阈值可在 设置 → 检测阈值 调整）">
        <DataTable cols={['信号', '名称', '触发条件', '证据来源']} rows={SPEC} />
      </Panel>
      <Panel title="纪律">
        <div className="muted">
          基线滑窗 [now-2w, now-w] 对比当前 [now-w, now]；同信号同源冷却 silence_window；
          存储不可用时整体暂停并标注降级，绝不把存储故障误报为设备失效。
        </div>
      </Panel>
    </Shell>
  );
}