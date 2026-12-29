'use client';
import { useState, useEffect, type FormEvent } from 'react';
import { useRouter } from 'next/navigation';
import { login } from '@/lib/api';
import { Button } from '@/components/ui';

// 登录页（easm 惯例：JSON 登录 + 服务端会话 cookie；失败原因如实展示）。
export default function LoginPage() {
  const router = useRouter();
  const [user, setUser] = useState('');
  const [pass, setPass] = useState('');
  const [err, setErr] = useState('');
  const [busy, setBusy] = useState(false);

  // 登录页跟随本地主题选择（未登录拿不到配置默认）。
  useEffect(() => {
    document.documentElement.dataset.theme = localStorage.getItem('aisoc-theme') || 'dark';
  }, []);

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setErr('');
    setBusy(true);
    try {
      await login(user.trim(), pass);
      const next = new URLSearchParams(window.location.search).get('next') || '/next/';
      router.replace(next.startsWith('/next/') ? next : '/next/');
    } catch (ex) {
      setErr(ex instanceof Error ? ex.message : '登录失败');
      setBusy(false);
    }
  };

  return (
    <div className="login-wrap">
      <form className="login-card panel stack" onSubmit={submit}>
        <div className="login-brand">AI-SOC <span>日志采集·清洗·入库·设备失效检测</span></div>
        <p className="dim">控制台登录（会话 cookie，服务端校验；agent 通道不受影响）</p>
        <label className="field"><span>用户名</span>
          <input value={user} onChange={(e) => setUser(e.target.value)} autoFocus autoComplete="username" />
        </label>
        <label className="field"><span>密码</span>
          <input type="password" value={pass} onChange={(e) => setPass(e.target.value)} autoComplete="current-password" />
        </label>
        {err && <div className="banner bad">{err}</div>}
        <Button disabled={busy || !user || !pass}>{busy ? '登录中…' : '登录'}</Button>
        <p className="dim">首次启用引导账号 admin / admin123，登录后请立即在 设置→认证 改密。</p>
      </form>
    </div>
  );
}