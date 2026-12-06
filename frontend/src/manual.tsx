import { useEffect, useRef, useState } from 'react';

type Channel = 'http' | 'websocket';
type Step = { kind: 'read' | 'update'; state?: string; reviewMilliseconds?: number };
type Task = { id: string; version: number; title: string; role: string; steps: Step[] };
type Fixture = { id: string; state: string; version: number };
type Run = { id: string; sessionId: string; task: Task; initial: Fixture };
type Reply = { status: number; data: Fixture | { error: string } };
type Report = {
  run: { completed: boolean };
  matches: {
    expected: { allowed: boolean } | null;
    observed: { status: number | null; recommendation: boolean | null } | null;
  }[];
};

async function json<T>(path: string, body?: unknown): Promise<T> {
  const options = body === undefined ? {} : {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body),
  };
  const response = await fetch(path, { ...options, signal: AbortSignal.timeout(6000) });
  if (!response.ok) throw new Error(`HTTP ${response.status}`);
  return response.json();
}

function socketReply<T>(socket: WebSocket): Promise<T> {
  return new Promise((resolve, reject) => {
    const controller = new AbortController();
    const timeout = window.setTimeout(() => {
      controller.abort();
      socket.close();
      reject(new Error('WebSocket не ответил вовремя'));
    }, 6000);
    const cleanup = () => {
      window.clearTimeout(timeout);
      controller.abort();
    };
    const options = { signal: controller.signal };
    const fail = () => {
      cleanup();
      reject(new Error('WebSocket закрыт'));
    };
    socket.addEventListener('error', fail, options);
    socket.addEventListener('close', fail, options);
    socket.addEventListener('message', (event) => {
      cleanup();
      try {
        resolve(JSON.parse(event.data));
      } catch {
        reject(new Error('Некорректный ответ WebSocket'));
      }
    }, options);
  });
}

export function ManualClient() {
  const [tasks, setTasks] = useState<Task[]>([]);
  const [task, setTask] = useState('poll');
  const [channel, setChannel] = useState<Channel>('http');
  const [run, setRun] = useState<Run>();
  const [object, setObject] = useState<Fixture>();
  const [stepNumber, setStepNumber] = useState(0);
  const [reviewReady, setReviewReady] = useState(true);
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState('');
  const [report, setReport] = useState<Report>();
  const socket = useRef<WebSocket | null>(null);
  const reviewTimer = useRef<number | undefined>(undefined);

  useEffect(() => {
    let active = true;
    void json<Task[]>('/api/scenarios')
      .then((catalog) => { if (active) setTasks(catalog); })
      .catch(() => { if (active) setMessage('Не удалось загрузить задания'); });
    return () => {
      active = false;
      window.clearTimeout(reviewTimer.current);
      socket.current?.close();
    };
  }, []);

  const running = run !== undefined && report === undefined;
  const step = running ? run.task.steps[stepNumber] : undefined;

  async function start() {
    setBusy(true);
    setReport(undefined);
    setRun(undefined);
    setObject(undefined);
    setMessage('');
    setStepNumber(0);
    setReviewReady(true);
    try {
      const created = await json<Run>('/api/runs', { task, channel, control: 'manual' });
      setRun(created);
      setObject(created.initial);
      if (channel === 'websocket') {
        const url = new URL('/api/ws', window.location.href);
        url.protocol = url.protocol === 'https:' ? 'wss:' : 'ws:';
        url.searchParams.set('session', created.sessionId);
        socket.current = new WebSocket(url);
        const hello = await socketReply<{ sessionId: string }>(socket.current);
        if (hello.sessionId !== created.sessionId) throw new Error('Сеанс WebSocket не совпал');
      }
    } catch (error) {
      socket.current?.close();
      setMessage(String(error));
    } finally {
      setBusy(false);
    }
  }

  async function finish(current: Run, finished: boolean) {
    const saved = await json<Report>(`/api/runs/${encodeURIComponent(current.id)}/finish`, { finished });
    socket.current?.close();
    socket.current = null;
    window.clearTimeout(reviewTimer.current);
    setReport(saved);
  }

  async function act() {
    if (!run || !object || !step) return;
    setBusy(true);
    setMessage('');
    try {
      const token = 'test-' + run.task.role;
      const update = step.kind === 'update' ? { state: step.state, expectedVersion: object.version } : undefined;
      let reply: Reply;
      if (channel === 'websocket') {
        const ws = socket.current;
        if (!ws || ws.readyState !== WebSocket.OPEN) throw new Error('WebSocket недоступен');
        const requestId = String(stepNumber + 1);
        const pending = socketReply<Reply & { requestId: string }>(ws);
        ws.send(JSON.stringify({ requestId, type: step.kind, token, data: { id: object.id, ...update } }));
        const response = await pending;
        if (response.requestId !== requestId) throw new Error('Получен ответ на другое обращение');
        reply = response;
      } else {
        const headers = { Authorization: 'Bearer ' + token, 'X-Session-ID': run.sessionId };
        const options = update
          ? { method: 'PATCH', headers: { ...headers, 'Content-Type': 'application/json' }, body: JSON.stringify(update) }
          : { headers };
        const response = await fetch(`/api/objects/${encodeURIComponent(object.id)}`, { ...options, signal: AbortSignal.timeout(6000) });
        reply = { status: response.status, data: await response.json() };
      }
      if ('id' in reply.data) setObject(reply.data);
      setMessage(`Ответ стенда: ${reply.status}${'error' in reply.data ? ' — ' + reply.data.error : ''}`);
      const next = stepNumber + 1;
      setStepNumber(next);
      if (next === run.task.steps.length) {
        await finish(run, true);
      } else {
        const delay = run.task.steps[next].reviewMilliseconds;
        if (delay) {
          setReviewReady(false);
          reviewTimer.current = window.setTimeout(() => setReviewReady(true), delay);
        }
      }
    } catch (error) {
      setMessage(String(error));
    } finally {
      setBusy(false);
    }
  }

  async function stop() {
    if (!run) return;
    setBusy(true);
    try {
      await finish(run, stepNumber === run.task.steps.length);
    } catch (error) {
      setMessage(String(error));
    } finally {
      setBusy(false);
    }
  }

  return (
    <section>
      <h2>Ручной клиент</h2>
      <p>
        <label>Задание <select value={task} disabled={running || busy} onChange={(event) => setTask(event.target.value)}>
          {tasks.map((item) => <option key={item.id} value={item.id}>{item.title}</option>)}
        </select></label>{' '}
        <label>Канал <select value={channel} disabled={running || busy} onChange={(event) => setChannel(event.target.value as Channel)}>
          <option value="http">HTTP</option>
          <option value="websocket">WebSocket</option>
        </select></label>{' '}
        <button disabled={running || busy || tasks.length === 0} onClick={() => void start()}>Новый прогон</button>
      </p>
      {run && object && (
        <p>Роль: {run.task.role === 'editor' ? 'редактор' : 'наблюдатель'}. Состояние: {object.state}. Версия: {object.version}.</p>
      )}
      {running && (
        <p>
          {step && <button disabled={busy || !reviewReady} onClick={() => void act()}>
            {step.kind === 'read' ? 'Прочитать состояние' : step.state === 'published' ? 'Опубликовать' : 'Изменить состояние'}
          </button>}{' '}
          <button disabled={busy} onClick={() => void stop()}>{step ? 'Прервать прогон' : 'Сохранить результат'}</button>
          {step && <span> Шаг {stepNumber + 1} из {run.task.steps.length}.</span>}
          {!reviewReady && <span> Ожидаем интервал проверки.</span>}
        </p>
      )}
      {message && <p role="status">{message}</p>}
      {report && <>
        <p>{report.run.completed ? 'Прогон завершён' : 'Прогон не завершён'}.</p>
        <ol>
          {report.matches.map((match, index) => (
            <li key={index}>
              Ожидаемая допустимость: {match.expected ? (match.expected.allowed ? 'разрешено' : 'запрещено') : 'нет разметки'}.
              {' '}Рекомендация: {match.observed?.recommendation == null ? 'нет' : match.observed.recommendation ? 'разрешить' : 'запретить'}.
              {' '}Ответ: {match.observed?.status ?? 'нет'}.
            </li>
          ))}
        </ol>
      </>}
    </section>
  );
}
