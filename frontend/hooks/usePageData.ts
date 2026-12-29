'use client';

import { useCallback, useEffect, useState } from 'react';
import { api } from '@/lib/api';

// 轮询拉取（默认 4s）：error 如实暴露，页面据此降级标注。
export function usePageData<T>(path: string, interval = 4000) {
  const [data, setData] = useState<T | null>(null);
  const [error, setError] = useState('');
  const [loading, setLoading] = useState(true);
  const reload = useCallback(async () => {
    try {
      setData(await api<T>(path));
      setError('');
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setLoading(false);
    }
  }, [path]);
  useEffect(() => {
    reload();
    const t = setInterval(reload, interval);
    return () => clearInterval(t);
  }, [reload, interval]);
  return { data, error, loading, reload };
}