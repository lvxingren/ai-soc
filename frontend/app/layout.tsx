import type { Metadata } from 'next';
import './globals.css';

export const metadata: Metadata = {
  title: 'AI-SOC · 日志采集清洗与设备失效检测',
  description: '采集 agent → 清洗 → ClickHouse 入库 → 实时安全设备失效检测；全事实口径',
};

export default function RootLayout({ children }: { children: React.ReactNode }) {
  return (
    <html lang="zh-CN">
      <body>{children}</body>
    </html>
  );
}