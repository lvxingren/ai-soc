// API 客户端：事实口径 —— 非 2xx 抛错（页面展示错误横幅，不伪造数据）。
// 401 = 会话失效：跳登录页（登录页自身除外）。
function gotoLogin() {
  if (typeof window === 'undefined') return;
  if (window.location.pathname.includes('/login')) return;
  window.location.href = '/next/login/?next=' + encodeURIComponent(window.location.pathname + window.location.search);
}

async function errOf(r: Response): Promise<Error> {
  let msg = r.statusText;
  try {
    const j = await r.json();
    if (j.error) msg = j.error;
  } catch {}
  return new Error(msg);
}

export async function api<T>(path: string): Promise<T> {
  const r = await fetch(path);
  if (!r.ok) {
    if (r.status === 401) gotoLogin();
    throw await errOf(r);
  }
  return r.json() as Promise<T>;
}

export async function post<T>(path: string, body: unknown): Promise<T> {
  const r = await fetch(path, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  });
  if (!r.ok) {
    if (r.status === 401 && !path.includes('/login')) gotoLogin();
    throw await errOf(r);
  }
  return r.json() as Promise<T>;
}

export async function del<T>(path: string): Promise<T> {
  const r = await fetch(path, { method: 'DELETE' });
  if (!r.ok) {
    if (r.status === 401) gotoLogin();
    throw await errOf(r);
  }
  return r.json() as Promise<T>;
}

export const login = (user: string, pass: string) => post<{ username: string; role: string }>('/api/login', { user, pass });
export const logout = () => post<{ ok: boolean }>('/api/logout', {});

export const fmtTs = (s?: string) => (s ? s.replace('T', ' ').replace(/\.\d+Z?$/, '').replace('Z', '') : '-');
export const num = (n: number | undefined | null) => (n ?? 0).toLocaleString();