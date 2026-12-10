import { ListChecks } from 'lucide-react';
import { useState, type FormEvent } from 'react';

import { useMe, useSaveSupportTopic, useSupportTopics, type SupportTopic } from '../api/hooks';
import { Empty, ErrorNotice, Loading, Notice, PageIcon } from '../components/ui';
import { SUBJECT } from './common';

// The topics students ask for (spec 36.2): every branch's, so only super
// admins change them; a topic is turned off rather than deleted.

type Subject = 'english' | 'math';

export function SupportTopicsPage() {
  const me = useMe().data;
  const topics = useSupportTopics();
  const [editing, setEditing] = useState<number | 'new' | null>(null);
  const canEdit = !!me?.rights.includes('support_topics');
  const list = topics.data?.topics ?? [];
  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>
            <PageIcon icon={ListChecks} />
            Support topics
          </h1>
          <p className="muted">What students ask a support teacher for. Each has a usual length and number of seats, which the teacher can change for a session.</p>
        </div>
        {canEdit && editing !== 'new' && (
          <button className="btn" onClick={() => setEditing('new')}>
            Add a topic
          </button>
        )}
      </div>
      {!canEdit && <Notice tone="info">The topics are every branch’s, so a manager or a methodist changes them.</Notice>}
      {editing === 'new' && <TopicForm onDone={() => setEditing(null)} position={(list.at(-1)?.position ?? 0) + 10} />}
      {topics.isPending ? (
        <Loading />
      ) : topics.isError ? (
        <ErrorNotice error={topics.error} />
      ) : list.length === 0 ? (
        <div className="table-wrap">
          <Empty>No topics yet.</Empty>
        </div>
      ) : (
        (['english', 'math'] as const).map((sub) => {
          const rows = list.filter((t) => t.subject === sub);
          if (rows.length === 0) return null;
          return (
            <div key={sub} className="panel">
              <h2>{SUBJECT[sub]}</h2>
              <div className="table-wrap">
                <table>
                  <thead>
                    <tr>
                      <th>Topic</th>
                      <th className="num" style={{ width: 110 }}>
                        Minutes
                      </th>
                      <th className="num" style={{ width: 90 }}>
                        Seats
                      </th>
                      <th className="num" style={{ width: 110 }}>
                        Asked for
                      </th>
                      <th style={{ width: 80 }} />
                      {canEdit && <th style={{ width: 90 }} />}
                    </tr>
                  </thead>
                  <tbody>
                    {rows.map((t) =>
                      editing === t.id ? (
                        <tr key={t.id}>
                          <td colSpan={canEdit ? 6 : 5}>
                            <TopicForm topic={t} onDone={() => setEditing(null)} position={t.position} />
                          </td>
                        </tr>
                      ) : (
                        <tr key={t.id}>
                          <td>
                            <b>{t.name}</b>
                            {t.description && <div className="small muted">{t.description}</div>}
                          </td>
                          <td className="num">{t.minutes}</td>
                          <td className="num">{t.capacity}</td>
                          <td className="num">{t.requests}</td>
                          <td>{t.active ? <span className="chip success">On</span> : <span className="chip plain">Off</span>}</td>
                          {canEdit && (
                            <td className="num">
                              <button className="btn link" onClick={() => setEditing(t.id)}>
                                Change
                              </button>
                            </td>
                          )}
                        </tr>
                      ),
                    )}
                  </tbody>
                </table>
              </div>
            </div>
          );
        })
      )}
    </div>
  );
}

function TopicForm({ topic, onDone, position }: { topic?: SupportTopic; onDone: () => void; position: number }) {
  const save = useSaveSupportTopic();
  const [subject, setSubject] = useState<Subject>(topic?.subject ?? 'math');
  const [name, setName] = useState(topic?.name ?? '');
  const [description, setDescription] = useState(topic?.description ?? '');
  const [minutes, setMinutes] = useState(topic?.minutes ?? 60);
  const [capacity, setCapacity] = useState(topic?.capacity ?? 6);
  const [order, setOrder] = useState(position);
  const [active, setActive] = useState(topic?.active ?? true);
  const submit = (e: FormEvent) => {
    e.preventDefault();
    save.mutate({ id: topic?.id ?? 0, body: { subject, name: name.trim(), description: description.trim(), minutes, capacity, position: order, active } }, { onSuccess: onDone });
  };
  return (
    <form className={topic ? 'stack' : 'panel'} onSubmit={submit} style={topic ? { gap: 12, padding: '6px 0' } : undefined}>
      {!topic && <h2 style={{ margin: 0 }}>Add a topic</h2>}
      <div className="grid-3">
        <div className="field">
          <label>Subject</label>
          <div className="seg" role="tablist" aria-label="Subject">
            {(['math', 'english'] as const).map((s) => (
              <button key={s} type="button" role="tab" aria-selected={subject === s} className={subject === s ? 'on' : ''} onClick={() => setSubject(s)}>
                {SUBJECT[s]}
              </button>
            ))}
          </div>
        </div>
        <div className="field" style={{ gridColumn: 'span 2' }}>
          <label htmlFor={`t-name-${topic?.id ?? 0}`}>Name</label>
          <input id={`t-name-${topic?.id ?? 0}`} className="input" required maxLength={80} value={name} onChange={(e) => setName(e.target.value)} placeholder="Linear equations" />
        </div>
      </div>
      <div className="field">
        <label htmlFor={`t-desc-${topic?.id ?? 0}`}>What it covers</label>
        <input id={`t-desc-${topic?.id ?? 0}`} className="input" maxLength={500} value={description} onChange={(e) => setDescription(e.target.value)} />
      </div>
      <div className="grid-3">
        <div className="field">
          <label htmlFor={`t-min-${topic?.id ?? 0}`}>Minutes</label>
          <input id={`t-min-${topic?.id ?? 0}`} className="input" type="number" min={15} max={180} step={5} value={minutes} onChange={(e) => setMinutes(Number(e.target.value) || 0)} />
        </div>
        <div className="field">
          <label htmlFor={`t-cap-${topic?.id ?? 0}`}>Seats</label>
          <input id={`t-cap-${topic?.id ?? 0}`} className="input" type="number" min={1} max={50} value={capacity} onChange={(e) => setCapacity(Number(e.target.value) || 0)} />
        </div>
        <div className="field">
          <label htmlFor={`t-pos-${topic?.id ?? 0}`}>Place in the list</label>
          <input id={`t-pos-${topic?.id ?? 0}`} className="input" type="number" min={0} max={10000} value={order} onChange={(e) => setOrder(Number(e.target.value) || 0)} />
        </div>
      </div>
      <div className="setting">
        <span className="small">{active ? 'Students can ask for it.' : 'Off: students can’t ask for it; what was asked stays.'}</span>
        <button type="button" className={`switch ${active ? 'on' : ''}`} role="switch" aria-checked={active} aria-label="Students can ask for it" onClick={() => setActive(!active)}>
          <span />
        </button>
      </div>
      {save.isError && <ErrorNotice error={save.error} title="Not saved" />}
      <div className="toolbar">
        <button className="btn" type="submit" disabled={save.isPending || name.trim() === ''}>
          {save.isPending ? 'Saving…' : topic ? 'Save' : 'Add'}
        </button>
        <button type="button" className="btn secondary" onClick={onDone}>
          Cancel
        </button>
      </div>
    </form>
  );
}
