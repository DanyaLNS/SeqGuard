import { useEffect, useState } from 'react';
import { createRoot } from 'react-dom/client';
import { ManualClient } from './manual';

const labels = {
  loading: 'Проверяем готовность сервиса…',
  ready: 'Сервис готов',
  unavailable: 'Сервис недоступен',
};

function App() {
  const [status, setStatus] = useState<keyof typeof labels>('loading');

  useEffect(() => {
    const controller = new AbortController();
    let nextCheck: number | undefined;

    async function checkReadiness() {
      const timeout = new AbortController();
      const timer = window.setTimeout(() => timeout.abort(), 3000);
      try {
        const response = await fetch('/api/health/ready', {
          signal: AbortSignal.any([controller.signal, timeout.signal]),
        });
        const result = response.ok ? await response.json() : null;
        if (!controller.signal.aborted) {
          setStatus(result?.status === 'ready' ? 'ready' : 'unavailable');
        }
      } catch {
        if (!controller.signal.aborted) {
          setStatus('unavailable');
        }
      } finally {
        window.clearTimeout(timer);
        if (!controller.signal.aborted) {
          nextCheck = window.setTimeout(checkReadiness, 3000);
        }
      }
    }

    void checkReadiness();
    return () => {
      controller.abort();
      window.clearTimeout(nextCheck);
    };
  }, []);

  return (
    <main>
      <h1>SeqGuard</h1>
      <p role="status">{labels[status]}</p>
      <ManualClient />
    </main>
  );
}

createRoot(document.getElementById('root')!).render(<App />);
