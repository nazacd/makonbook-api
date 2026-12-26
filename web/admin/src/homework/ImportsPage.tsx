import { FileInput } from 'lucide-react';
import { useState } from 'react';

import { describe } from '../api/client';
import {
  useHomeworkFailures,
  useHomeworkImports,
  useHomeworkSettings,
  useHomeworkUsage,
  useSaveHomeworkSettings,
  type HomeworkImport,
  type HomeworkSettings,
  type HomeworkUsage,
} from '../api/hooks';
import { Empty, ErrorNotice, Loading, Notice, PageIcon } from '../components/ui';
import { msg, num, t, tn } from '../i18n';
import { cap, dateTime, monthYear } from '../lib/dates';

// What reading teachers' PDFs costs (spec 46.10): the switch, the limits,
// and what it cost by month and teacher. The CEO and the IT moderator.

const usd = (n: number) => '$' + num(n, { minimumFractionDigits: 2, maximumFractionDigits: 2 });

type Field = { key: 'max_mb' | 'max_pages' | 'per_day' | 'month_dollars'; label: string; help: string; min: number; max: number; unit: string };

const FIELDS: Field[] = [
  { key: 'max_mb', label: msg('Largest file'), help: msg('A scan with photos is large; a PDF made on a computer rarely is.'), min: 1, max: 40, unit: msg('MB') },
  { key: 'max_pages', label: msg('Pages in one file'), help: msg('A homework has a few pages. A higher limit lets whole books in.'), min: 1, max: 100, unit: msg('pages') },
  { key: 'per_day', label: msg('Imports a teacher a day'), help: msg('Saved homework given again doesn’t count.'), min: 0, max: 100, unit: msg('imports') },
  {
    key: 'month_dollars',
    label: msg('Money a month, all teachers together'),
    help: msg('A file that would go over it waits for the next month. Saved homework can still be given.'),
    min: 0,
    max: 1000,
    unit: msg('dollars'),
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
          <p className="muted">{t('Teachers upload a PDF; an AI reads and solves its questions, the teacher checks what is unsure and gives them to their groups. Reading costs money, so it has limits.')}</p>
        </div>
      </div>
      <Problems />
      {settings.isPending ? (
        <Loading />
      ) : settings.isError ? (
        <ErrorNotice error={settings.error} />
      ) : (
        <Limits key={settings.data.updated_at} saved={settings.data} />
      )}
      <Readings />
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
        save.mutate({ import_on: draft.import_on, max_mb: draft.max_mb, max_pages: draft.max_pages, per_day: draft.per_day, month_dollars: draft.month_dollars });
      }}>
      {!saved.import_ready && <Notice tone="warning">{t('This server can’t read PDFs yet: it needs the key and the storage in its settings.')}</Notice>}
      <div className="setting">
        <span>
          <strong>{t('Teachers can import')}</strong>
          <span className="small muted" style={{ display: 'block' }}>
            {tn(saved.used_month, 'This month: {used} of {all} for {n} import, {left} left.', 'This month: {used} of {all} for {n} imports, {left} left.', {
              used: usd(saved.used_dollars),
              all: usd(saved.month_dollars),
              left: usd(saved.left_dollars),
            })}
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

type Problem = 'ai_key' | 'ai_money' | 'ai_model' | 'ai_account' | 'storage' | 'month_limit';

const PROBLEMS: Record<Problem, { title: string; todo: string }> = {
  ai_key: { title: msg('The AI’s provider doesn’t accept the server’s key'), todo: msg('Put a valid key into the server’s settings.') },
  ai_money: { title: msg('The account at the AI’s provider has no money left'), todo: msg('Add credit there, or raise its spending limit.') },
  ai_model: { title: msg('The account at the AI’s provider may not use one of the models'), todo: msg('Allow the model there, or name another one in the server’s settings.') },
  ai_account: { title: msg('The AI’s provider refuses every request'), todo: msg('Look at the account there: most often it has no credit left.') },
  storage: { title: msg('The file storage doesn’t answer'), todo: msg('Look at the storage’s account and the server’s settings.') },
  month_limit: { title: msg('This month’s money for reading PDFs is used up'), todo: msg('Raise it below, or wait for the next month.') },
};

// What only the office can solve. Teachers see that the school looks at it.
function Problems() {
  const list = useHomeworkImports();
  return (
    <>
      {(list.data?.pages[0]?.problems ?? []).map((p) => (
        <Notice key={p.code + p.model} tone={p.code === 'ai_model' ? 'warning' : 'error'} title={p.model ? `${t(PROBLEMS[p.code].title)}: ${p.model}` : t(PROBLEMS[p.code].title)}>
          <span>
            {t(PROBLEMS[p.code].todo)}{' '}
            {p.code === 'ai_model'
              ? t('Since {when}. PDFs are read with the other model if it can be used.', { when: dateTime(p.since) })
              : t('PDFs wait since {when}. They are read by themselves afterwards.', { when: dateTime(p.since) })}
          </span>
          {p.message && <span className="small muted" style={{ display: 'block' }}>{p.message}</span>}
        </Notice>
      ))}
    </>
  );
}

const STATES: Record<HomeworkImport['state'], string> = {
  queued: msg('In the queue|homework'),
  reading: msg('Being read|homework'),
  waiting: msg('Waits|homework'),
  read: msg('Read|homework'),
  failed: msg('Not read|homework'),
  deleted: msg('Deleted|homework'),
};

const WHY: Record<string, string> = {
  no_questions: msg('No exercises in it'),
  too_many_questions: msg('Too many exercises'),
  too_many_pages: msg('Too many pages'),
  unreadable: msg('The file can’t be opened'),
  unclear: msg('The scan can’t be read'),
  stopped: msg('Stopped'),
  ai_not_allowed: msg('The teacher said no to the AI'),
  month_limit: msg('The month’s money was used up'),
  busy: msg('The AI is busy: it goes on by itself'),
};

const STEPS: Record<string, string> = {
  outline: msg('Finding the exercises'),
  read: msg('Reading a page'),
  count: msg('Counting the questions'),
  key: msg('Reading the answers'),
  pictures: msg('Finding pictures'),
  solve: msg('Solving'),
  again: msg('Solving once more'),
};

function Readings() {
  const list = useHomeworkImports();
  if (list.isPending) return <Loading />;
  if (list.isError) return <ErrorNotice error={list.error} />;
  const imports = list.data.pages.flatMap((p) => p.imports);
  if (imports.length === 0) return null;
  return (
    <section className="panel stack" style={{ gap: 12 }}>
      <h2 style={{ margin: 0 }}>{t('Latest imports')}</h2>
      <div className="table-wrap">
        <table>
          <thead>
            <tr>
              <th>{t('Uploaded')}</th>
              <th>{t('Teacher')}</th>
              <th>{t('State')}</th>
              <th className="num">{t('Pages')}</th>
              <th className="num">{t('Questions')}</th>
              <th className="num">{t('Cost|homework')}</th>
              <th>{t('Requests that failed')}</th>
            </tr>
          </thead>
          <tbody>
            {imports.map((r) => (
              <Reading key={r.id} r={r} />
            ))}
          </tbody>
        </table>
      </div>
      {list.hasNextPage && <Earlier busy={list.isFetchingNextPage} onClick={() => void list.fetchNextPage()} />}
    </section>
  );
}

function Earlier({ busy, onClick }: { busy: boolean; onClick: () => void }) {
  return (
    <button type="button" className="btn secondary small" style={{ alignSelf: 'flex-start' }} disabled={busy} onClick={onClick}>
      {busy ? t('Loading…') : t('Show earlier ones')}
    </button>
  );
}

function Reading({ r }: { r: HomeworkImport }) {
  const code = r.state === 'failed' ? (r.problem ?? 'stopped') : r.state === 'waiting' ? r.waiting : null;
  const why = code ? (WHY[code] ?? PROBLEMS[code as Problem]?.title) : null;
  return (
    <tr>
      <td className="tabular">{dateTime(r.created_at)}</td>
      <td>{r.teacher}</td>
      <td>
        {t(STATES[r.state])}
        {why && <span className="small muted" style={{ display: 'block' }}>{t(why)}</span>}
        {r.state === 'waiting' && r.next_try_at && (
          <span className="small muted" style={{ display: 'block' }}>{t('Goes on {when}', { when: dateTime(r.next_try_at) })}</span>
        )}
      </td>
      <td className="num tabular">{num(r.pages)}</td>
      <td className="num tabular">{num(r.questions)}</td>
      <td className="num tabular">{usd(r.dollars)}</td>
      <td>
        {r.failures === 0 ? <span className="faint">{t('None|requests')}</span> : <Failures id={r.id} n={r.failures} />}
      </td>
    </tr>
  );
}

function Failures({ id, n }: { id: number; n: number }) {
  const [open, setOpen] = useState(false);
  const list = useHomeworkFailures(id, open);
  return (
    <details onToggle={(e) => setOpen(e.currentTarget.open)}>
      <summary>{num(n)}</summary>
      {list.isError && <ErrorNotice error={list.error} />}
      <ul className="small" style={{ margin: '6px 0', paddingLeft: 16 }}>
        {(list.data?.pages ?? [])
          .flatMap((p) => p.failures)
          .map((f) => (
            <li key={f.id} style={{ overflowWrap: 'anywhere' }}>
              {dateTime(f.at)}: {t(STEPS[f.step] ?? f.step)}
              {f.page != null && <>, {t('page {n}', { n: num(f.page) })}</>}
              {'. '}
              {f.kind === 'ceiling' ? (
                t('The PDF used what one PDF may cost: the rest is left to the teacher.')
              ) : (
                <code>{[f.status, f.kind, f.request_id, f.model].filter(Boolean).join(' · ')}</code>
              )}
              {f.message && <span className="muted"> {f.message}</span>}
            </li>
          ))}
      </ul>
      {list.hasNextPage && <Earlier busy={list.isFetchingNextPage} onClick={() => void list.fetchNextPage()} />}
    </details>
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
  const cost = rows.reduce((n, r) => n + r.dollars, 0);
  return (
    <section className="panel stack" style={{ gap: 12 }}>
      <h2 style={{ margin: 0 }}>{cap(monthYear(`${month}-01`))}</h2>
      <div className="table-wrap">
        <table>
          <thead>
            <tr>
              <th>{t('Teacher')}</th>
              <th className="num">{t('Imports')}</th>
              <th className="num">{t('Not read')}</th>
              <th className="num">{t('Pages')}</th>
              <th className="num">{t('Questions')}</th>
              <th className="num">{t('Cost|homework')}</th>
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
                <td className="num tabular">{usd(r.dollars)}</td>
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
                <td className="num tabular">
                  <strong>{usd(cost)}</strong>
                </td>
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
