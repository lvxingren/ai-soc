'use client';

import type { ReactNode } from 'react';

export function Panel({ title, extra, children }: { title: string; extra?: ReactNode; children: ReactNode }) {
  return (
    <section className="panel">
      <header className="panel-h">
        <h3>{title}</h3>
        {extra}
      </header>
      <div className="panel-b">{children}</div>
    </section>
  );
}

export function Badge({ kind, children }: { kind: 'ok' | 'warn' | 'bad' | 'info'; children: ReactNode }) {
  return <span className={'badge ' + kind}>{children}</span>;
}

export function Button({ onClick, kind, disabled, children }: { onClick?: () => void; kind?: 'primary' | 'ghost'; disabled?: boolean; children: ReactNode }) {
  return (
    <button className={'btn ' + (kind || 'ghost')} onClick={onClick} disabled={disabled}>
      {children}
    </button>
  );
}

export function PageError({ msg }: { msg: string }) {
  return <div className="banner bad">数据不可用：{msg}（不展示伪造数据）</div>;
}

export function PageLoading() {
  return <div className="muted">加载中…</div>;
}

export function DataTable({ cols, rows, empty }: { cols: string[]; rows: ReactNode[][]; empty?: string }) {
  if (!rows.length) return <div className="muted">{empty || '暂无数据（事实口径：无数据即空）'}</div>;
  return (
    <div className="tbl-wrap">
      <table>
        <thead>
          <tr>{cols.map((c) => <th key={c}>{c}</th>)}</tr>
        </thead>
        <tbody>
          {rows.map((r, i) => (
            <tr key={i}>{r.map((c, j) => <td key={j}>{c}</td>)}</tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

export function Field({ label, help, children }: { label: string; help?: ReactNode; children: ReactNode }) {
  return (
    <label className="field">
      <span className="field-l">{label}</span>
      {children}
      {help && <span className="field-help">{help}</span>}
    </label>
  );
}

export function Cards({ items }: { items: { label: string; value: ReactNode; tone?: 'ok' | 'warn' | 'bad' }[] }) {
  return (
    <div className="cards">
      {items.map((it) => (
        <div className={'card ' + (it.tone || '')} key={it.label}>
          <div className="card-v">{it.value}</div>
          <div className="card-l">{it.label}</div>
        </div>
      ))}
    </div>
  );
}