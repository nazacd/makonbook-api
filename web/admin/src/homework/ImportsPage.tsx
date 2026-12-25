import { FileInput } from 'lucide-react';
import { useState } from 'react';

import { describe } from '../api/client';
import { useHomeworkSettings, useHomeworkUsage, useSaveHomeworkSettings, type HomeworkSettings, type HomeworkUsage } from '../api/hooks';
import { Empty, ErrorNotice, Loading, Notice, PageIcon } from '../components/ui';
import { msg, num, t } from '../i18n';
import { dateTime, monthYear } from '../lib/dates';

// What reading teachers' PDFs costs (spec 44.10): the switch, the limits,
// and the tokens used by month and teacher. The CEO and the IT moderator.

type Field = { key: 'max_mb' | 'max_pages' | 'per_day' | 'per_month'; label: string; help: string; min: number; max: number; unit: string };

const FIELDS: Field[] = [
  { key: 'max_mb', label: msg('Largest file'), help: msg('A scan with photos is large; a PDF made on a computer rarely is.'), min: 1, max: 40, unit: msg('MB') },
  { key: 'max_pages', label: msg('Pages in one file'), help: msg('A homework has a few pages. A higher limit lets whole books in.'), min: 1, max: 100, unit: msg('pages') },
  { key: 'per_day', label: msg('Imports a teacher a day'), help: msg('Saved homework given again doesn’t count.'), min: 0, max: 100, unit: msg('imports') },
  {
    key: 'per_month',
    label: msg('Imports a month, all teachers together'),
    help: msg('Once they are used up, nobody imports until the next month. Saved homework can still be given.'),
    min: 0,
    max: 100_000,
    unit: msg('imports'),
  },
];

export function HomeworkImportsPage() {
  const settings = useHomeworkSettings();
  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>
            <PageIcon icon={FileInput} />
            {t('Homework from PDFs')}
          </h1>
          <p className="muted">{t('Teachers upload a PDF; its questions are read, solved twice and checked by the teacher, then given to their groups. Reading costs money, so it has limits.')}</p>
        </div>
      </div>
      {settings.isPending ? (
        <Loading />
      ) : settings.isError ? (
        <ErrorNotice error={settings.error} />
      ) : (
        <Limits key={settings.data.updated_at} saved={settings.data} />
      )}
      <Usage />
    </div>
  );
}

function Limits({ saved }: { saved: HomeworkSettings }) {
  const save = useSaveHomeworkSettings();
  const [draft, setDraft] = useState(saved);
  const changed = FIELDS.some((f) => draft[f.key] !== saved[f.key]) || draft.import_on !== saved.import_on;
  return (
    <form
      className="card stack"
      style={{ gap: 14 }}
      onSubmit={(e) => {
        e.preventDefault();
        save.mutate({ import_on: draft.import_on, max_mb: draft.max_mb, max_pages: draft.max_pages, per_day: draft.per_day, per_month: draft.per_month });
      }}>
      {!saved.import_ready && <Notice tone="warning">{t('This server can’t read PDFs yet: it needs the key and the storage in its settings.')}</Notice>}
      <div className="setting">
        <span>
          <strong>{t('Teachers can import')}</strong>
          <span className="small muted" style={{ display: 'block' }}>
            {t('Used this month: {used} of {all} imports.', { used: num(saved.used_month), all: num(saved.per_month) })}
          </span>
        </span>
        <button
          type="button"
          role="switch"
          aria-checked={draft.import_on}
          aria-label={t('Teachers can import')}
          className={draft.import_on ? 'switch on' : 'switch'}
          onClick={() => setDraft({ ...draft, import_on: !draft.import_on })}>
          <span />
        </button>
      </div>
      {FIELDS.map((f) => (
        <label key={f.key} className="field setting">
          <span>
            <strong>{t(f.label)}</strong>
            <span className="small muted" style={{ display: 'block' }}>
              {t(f.help)}
            </span>
          </span>
          <span className="toolbar" style={{ gap: 6 }}>
            <input
              className="input"
              style={{ width: 110, textAlign: 'right' }}
              type="number"
              min={f.min}
              max={f.max}
              value={draft[f.key]}
              onChange={(e) => setDraft({ ...draft, [f.key]: e.target.value === '' ? 0 : Number(e.target.value) })}
            />
            <span className="small muted" style={{ width: 64 }}>
              {t(f.unit)}
            </span>
          </span>
        </label>
      ))}
      {save.isError && (
        <Notice tone="error" title={t('Couldn’t save')}>
          {describe(save.error)}
        </Notice>
      )}
      <div className="toolbar" style={{ justifyContent: 'space-between' }}>
        <span className="small faint">{saved.updated_by ? t('Last changed by {name}, {when}', { name: saved.updated_by, when: dateTime(saved.updated_at) }) : ''}</span>
        <button className="btn" disabled={!changed || save.isPending}>
          {save.isPending ? t('Saving…') : t('Save')}
        </button>
      </div>
    </form>
  );
}

function Usage() {
  const usage = useHomeworkUsage();
  if (usage.isPending) return <Loading />;
  if (usage.isError) return <ErrorNotice error={usage.error} />;
  const rows = usage.data.usage;
  if (rows.length === 0) return <Empty>{t('Nobody has imported a PDF yet.')}</Empty>;
  const months = [...new Set(rows.map((r) => r.month))];
  return (
    <>
      {months.map((m) => (
        <Month key={m} month={m} rows={rows.filter((r) => r.month === m)} />
      ))}
    </>
  );
}

function Month({ month, rows }: { month: string; rows: HomeworkUsage[] }) {
  const sum = (key: 'imports' | 'failed' | 'pages' | 'questions' | 'tokens_in' | 'tokens_out') => num(rows.reduce((n, r) => n + r[key], 0));
  return (
    <section className="panel">
      <div className="table-wrap">
        <table>
          <caption className="card-head" style={{ textAlign: 'left', padding: '12px 16px' }}>
            <strong>{monthYear(`${month}-01`)}</strong>
          </caption>
          <thead>
            <tr>
              <th>{t('Teacher')}</th>
              <th className="num">{t('Imports')}</th>
              <th className="num">{t('Not read')}</th>
              <th className="num">{t('Pages')}</th>
              <th className="num">{t('Questions')}</th>
              <th className="num">{t('Tokens read')}</th>
              <th className="num">{t('Tokens written')}</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((r) => (
              <tr key={r.teacher_id}>
                <td>{r.teacher}</td>
                <td className="num tabular">{num(r.imports)}</td>
                <td className="num tabular">{num(r.failed)}</td>
                <td className="num tabular">{num(r.pages)}</td>
                <td className="num tabular">{num(r.questions)}</td>
                <td className="num tabular">{num(r.tokens_in)}</td>
                <td className="num tabular">{num(r.tokens_out)}</td>
              </tr>
            ))}
            {rows.length > 1 && (
              <tr>
                <td>
                  <strong>{t('Together')}</strong>
                </td>
                <td className="num tabular">{sum('imports')}</td>
                <td className="num tabular">{sum('failed')}</td>
                <td className="num tabular">{sum('pages')}</td>
                <td className="num tabular">{sum('questions')}</td>
                <td className="num tabular">{sum('tokens_in')}</td>
                <td className="num tabular">{sum('tokens_out')}</td>
              </tr>
            )}
          </tbody>
        </table>
      </div>
    </section>
  );
}
