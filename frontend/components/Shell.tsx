'use client';

import Link from 'next/link';
import { usePathname } from 'next/navigation';
import { useEffect, useState, type ReactNode } from 'react';
import { usePageData } from '@/hooks/usePageData';
import { logout } from '@/lib/api';

// 一级标题横向、二级标题左侧（沿用既定 IA 惯例）。
const IA: { key: string; label: string; href: string; subs: { label: string; href: string }[] }[] = [
  { key: 'overview', label: '总览', href: '/', subs: [{ label: '运行总览', href: '/' }] },
  {
    key: 'collect', label: '采集管理', href: '/collect/', subs: [
      { label: 'Agent 状态', href: '/collect/' },
      { label: '文件断点', href: '/collect/files/' },
    ],
  },
  {
    key: 'clean', label: '清洗质量', href: '/clean/', subs: [
      { label: '质量统计', href: '/clean/' },
      { label: '五元组提示', href: '/clean/hints/' },
    ],
  },
  { key: 'query', label: '日志查询', href: '/query/', subs: [{ label: '事件检索', href: '/query/' }] },
  {
    key: 'detect', label: '失效检测', href: '/detect/', subs: [
      { label: '实时信号', href: '/detect/' },
      { label: '信号口径', href: '/detect/spec/' },
    ],
  },
  {
    key: 'alert', label: '告警与案件', href: '/alert/', subs: [
      { label: '告警', href: '/alert/' },
      { label: '案件', href: '/alert/cases/' },
    ],
  },
  {
    key: 'ops', label: '运营', href: '/ops/dlq/', subs: [
      { label: '死信回放', href: '/ops/dlq/' },
      { label: '审计', href: '/ops/audit/' },
    ],
  },
  {
    key: 'settings', label: '设置', href: '/settings/', subs: [
      { label: '平台配置', href: '/settings/' },
      { label: 'Agent 配置', href: '/settings/agents/' },
    ],
  },
];

type Health = { store_ok: boolean; store_err: string; store_enabled: boolean; kafka: { running: boolean; consumed: number; last_error: string } };
type Session = { username: string; role: string; auth_enabled: boolean; appearance: { theme: string; accent: string } };

export function Shell({ children }: { children: ReactNode }) {
  const path = usePathname() || '/';
  const active = IA.find((m) => (m.href === '/' ? path === '/' : path.startsWith(m.href))) || IA[0];
  const { data: h } = usePageData<Health>('/api/health', 5000);
  const [sess, setSess] = useState<Session | null>(null);
  // null = 未决（等配置默认）；本地切换才写 localStorage，避免首帧竞态盖掉配置默认。
  const [theme, setTheme] = useState<string | null>(() =>
    (typeof window !== 'undefined' ? localStorage.getItem('aisoc-theme') : null));

  // 会话身份 + 配置默认外观（本地切换优先于配置默认）。
  useEffect(() => {
    fetch('/api/session').then(async (r) => {
      if (r.status === 401) {
        window.location.href = '/next/login/?next=' + encodeURIComponent(path);
        return;
      }
      if (r.ok) {
        const s: Session = await r.json();
        setSess(s);
        if (!localStorage.getItem('aisoc-theme')) setTheme(s.appearance?.theme || 'dark');
      }
    }).catch(() => {});
  }, [path]);
  useEffect(() => {
    document.documentElement.dataset.theme = theme || 'dark';
  }, [theme]);
  useEffect(() => {
    if (sess?.appearance?.accent) document.documentElement.style.setProperty('--acc-user', sess.appearance.accent);
  }, [sess?.appearance?.accent]);

  return (
    <div className="shell">
      <header className="top">
        <div className="brand">AI-SOC <span>日志采集·清洗·入库·设备失效检测</span></div>
        <nav className="l1">
          {IA.map((m) => (
            <Link key={m.key} href={m.href} className={m.key === active.key ? 'on' : ''}>{m.label}</Link>
          ))}
        </nav>
        <div className="top-status">
          {h ? (
            h.store_ok ? <span className="badge ok">存储已连接</span>
              : <span className="badge bad">存储未连接{h.store_enabled ? '：' + h.store_err : '（未配置）'}</span>
          ) : <span className="badge warn">平台不可达</span>}
          {h?.kafka?.running && <span className="badge info">Kafka 消费中 {h.kafka.consumed}</span>}
          <button className="btn theme-btn" onClick={() => {
            const next = (theme || 'dark') === 'dark' ? 'light' : 'dark';
            localStorage.setItem('aisoc-theme', next);
            setTheme(next);
          }}>
            {(theme || 'dark') === 'dark' ? '切白主题' : '切黑主题'}
          </button>
          {sess && sess.auth_enabled && (
            <>
              <span className="badge info">{sess.username}（{sess.role}）</span>
              <button className="btn" onClick={async () => { await logout(); window.location.href = '/next/login/'; }}>登出</button>
            </>
          )}
        </div>
      </header>
      <div className="body">
        <aside className="l2">
          {active.subs.map((s) => (
            <Link key={s.href} href={s.href} className={path === s.href ? 'on' : ''}>{s.label}</Link>
          ))}
        </aside>
        <main className="main">{children}</main>
      </div>
    </div>
  );
}