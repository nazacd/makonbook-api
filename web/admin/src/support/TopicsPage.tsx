import { ListChecks } from 'lucide-react';
import { useState, type FormEvent } from 'react';

import { useMe, useSaveSupportTopic, useSupportTopics, type SupportTopic } from '../api/hooks';
import { Empty, ErrorNotice, Loading, Notice, PageIcon } from '../components/ui';
import { t } from '../i18n';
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
            {t('Support topics')}
          </h1>
          <p className="muted">{t('What students ask a support teacher for. Each has a usual length and number of seats, which the teacher can change for a session.')}</p>
        </div>
        {canEdit && editing !== 'new' && (
          <button className="btn" onClick={() => setEditing('new')}>
            {t('Add a topic')}
          </button>
        )}
      </div>
      {!canEdit && <Notice tone="info">{t('The topics are every branch’s, so a manager or a methodist changes them.')}</Notice>}
      {editing === 'new' && <TopicForm onDone={() => setEditing(null)} position={(list.at(-1)?.position ?? 0) + 10} />}
      {topics.isPending ? (
        <Loading />
      ) : topics.isError ? (
        <ErrorNotice error={topics.error} />
      ) : list.length === 0 ? (
        <div className="table-wrap">
          <Empty>{t('No topics yet.')}</Empty>
        </div>
      ) : (
        (['english', 'math'] as const).map((sub) => {
          const rows = list.filter((x) => x.subject === sub);
          if (rows.length === 0) return null;
          return (
            <div key={sub} className="panel">
              <h2>{t(SUBJECT[sub])}</h2>
              <div className="table-wrap">
                <table>
                  <thead>
                    <tr>
                      <th>{t('Topic')}</th>
                      <th className="num" style={{ width: 110 }}>
                        {t('Minutes')}
                      </th>
                      <th className="num" style={{ width: 90 }}>
                        {t('Seats')}
                      </th>
                      <th className="num" style={{ width: 110 }}>
                        {t('Asked for')}
                      </th>
                      <th style={{ width: 80 }} />
                      {canEdit && <th style={{ width: 90 }} />}
                    </tr>
                  </thead>
                  <tbody>
                    {rows.map((x) =>
                      editing === x.id ? (
                        <tr key={x.id}>
                          <td colSpan={canEdit ? 6 : 5}>
                            <TopicForm topic={x} onDone={() => setEditing(null)} position={x.position} />
                          </td>
                        </tr>
                      ) : (
                        <tr key={x.id}>
                          <td>
                            <b>{x.name}</b>
                            {x.description && <div className="small muted">{x.description}</div>}
                          </td>
                          <td className="num">{x.minutes}</td>
                          <td className="num">{x.capacity}</td>
                          <td className="num">{x.requests}</td>
                          <td>{x.active ? <span className="chip success">{t('On')}</span> : <span className="chip plain">{t('Off')}</span>}</td>
                          {canEdit && (
                            <td className="num">
                              <button className="btn link" onClick={() => setEditing(x.id)}>
                                {t('Change')}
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
      {!topic && <h2 style={{ margin: 0 }}>{t('Add a topic')}</h2>}
      <div className="grid-3">
        <div className="field">
          <label>{t('Subject')}</label>
          <div className="seg" role="tablist" aria-label={t('Subject')}>
            {(['math', 'english'] as const).map((s) => (
              <button key={s} type="button" role="tab" aria-selected={subject === s} className={subject === s ? 'on' : ''} onClick={() => setSubject(s)}>
                {t(SUBJECT[s])}
              </button>
            ))}
          </div>
        </div>
        <div className="field" style={{ gridColumn: 'span 2' }}>
          <label htmlFor={`t-name-${topic?.id ?? 0}`}>{t('Name|topic')}</label>
          <input
            id={`t-name-${topic?.id ?? 0}`}
            className="input"
            required
            maxLength={80}
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder={t('Linear equations')}
          />
        </div>
      </div>
      <div className="field">
        <label htmlFor={`t-desc-${topic?.id ?? 0}`}>{t('What it covers')}</label>
        <input id={`t-desc-${topic?.id ?? 0}`} className="input" maxLength={500} value={description} onChange={(e) => setDescription(e.target.value)} />
      </div>
      <div className="grid-3">
        <div className="field">
          <label htmlFor={`t-min-${topic?.id ?? 0}`}>{t('Minutes')}</label>
          <input id={`t-min-${topic?.id ?? 0}`} className="input" type="number" min={15} max={180} step={5} value={minutes} onChange={(e) => setMinutes(Number(e.target.value) || 0)} />
        </div>
        <div className="field">
          <label htmlFor={`t-cap-${topic?.id ?? 0}`}>{t('Seats')}</label>
          <input id={`t-cap-${topic?.id ?? 0}`} className="input" type="number" min={1} max={50} value={capacity} onChange={(e) => setCapacity(Number(e.target.value) || 0)} />
        </div>
        <div className="field">
          <label htmlFor={`t-pos-${topic?.id ?? 0}`}>{t('Place in the list')}</label>
          <input id={`t-pos-${topic?.id ?? 0}`} className="input" type="number" min={0} max={10000} value={order} onChange={(e) => setOrder(Number(e.target.value) || 0)} />
        </div>
      </div>
      <div className="setting">
        <span className="small">{active ? t('Students can ask for it.') : t('Off: students can’t ask for it; what was asked stays.')}</span>
        <button type="button" className={`switch ${active ? 'on' : ''}`} role="switch" aria-checked={active} aria-label={t('Students can ask for it')} onClick={() => setActive(!active)}>
          <span />
        </button>
      </div>
      {save.isError && <ErrorNotice error={save.error} title={t('Not saved')} />}
      <div className="toolbar">
        <button className="btn" type="submit" disabled={save.isPending || name.trim() === ''}>
          {save.isPending ? t('Saving…') : topic ? t('Save') : t('Add')}
        </button>
        <button type="button" className="btn secondary" onClick={onDone}>
          {t('Cancel')}
        </button>
      </div>
    </form>
  );
}
