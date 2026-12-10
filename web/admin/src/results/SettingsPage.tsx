import { SlidersHorizontal } from 'lucide-react';
import { useState } from 'react';

import { rematchRunning, useSatMerge, useSatRematch, useSatRematchRun, useSatSaveThresholds, useSatSetSender, useSatSettings, type SatSettings, type SatThresholds } from '../api/hooks';
import { Empty, ErrorNotice, Notice, PageIcon } from '../components/ui';
import { dateTime } from '../lib/dates';
import { plural, Waiting } from './common';
import { Portraits } from './Portraits';
import { TeacherPicker } from './pickers';

// The results' settings (spec 37.5 to 37.10), the results_settings right: how the
// results bot is doing, the thresholds, matching again, teachers HolliHop
// has twice, whose results each Telegram account posts, and the teachers'
// portraits.

export function SatSettingsPage() {
  const q = useSatSettings();
  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>
            <PageIcon icon={SlidersHorizontal} />
            Results settings
          </h1>
          <p className="muted">What counts for a teacher, and the corrections HolliHop can’t make itself.</p>
        </div>
      </div>
      {q.isPending ? (
        <Waiting reason={q.failureReason} />
      ) : q.isError ? (
        <ErrorNotice error={q.error} />
      ) : (
        <>
          <Bot bot={q.data.bot} />
          <div className="grid-2">
            <Thresholds key={`${q.data.thresholds.math}-${q.data.thresholds.english}`} s={q.data} />
            <Rematch />
          </div>
          <Merges s={q.data} />
          <Senders s={q.data} />
        </>
      )}
      <Portraits />
    </div>
  );
}

const BOT_STATE: Record<SatSettings['bot']['state'], { label: string; tone: string }> = {
  ok: { label: 'Working', tone: 'success' },
  trouble: { label: 'Needs a fix', tone: 'warning' },
  stopped: { label: 'Not running', tone: 'danger' },
  off: { label: 'Not started', tone: '' },
};

/** "3 minutes ago", or the date and time for longer ago. */
function ago(iso: string | null): string {
  if (!iso) return 'never';
  const min = Math.round((Date.now() - new Date(iso).getTime()) / 60_000);
  if (min < 1) return 'just now';
  if (min < 60) return `${plural(min, 'minute')} ago`;
  return dateTime(iso);
}

/** The results bot, as it last wrote down how it is doing (spec 37.5). */
function Bot({ bot }: { bot: SatSettings['bot'] }) {
  const st = BOT_STATE[bot.state];
  const at = bot.username ? `@${bot.username}` : 'The bot';
  return (
    <section className="card stack" style={{ gap: 10 }}>
      <div className="toolbar" style={{ justifyContent: 'space-between' }}>
        <h2>The results bot</h2>
        <span className={`chip ${st.tone}`}>{st.label}</span>
      </div>
      {bot.state === 'off' ? (
        <p className="small">
          It hasn’t started on this server yet. Check that <code>.env</code> has <code>TELEGRAM_RESULTS_TOKEN</code> and <code>TELEGRAM_RESULTS_CHAT_ID</code>, and that
          the compose file has the <code>results-bot</code> service (deploy/DEPLOY.md), then run <code>docker compose up -d</code>.
        </p>
      ) : bot.state === 'stopped' ? (
        <p className="small">
          Not heard from since {ago(bot.seen_at)}. On the server, <code>docker compose ps results-bot</code> says whether it runs, and{' '}
          <code>docker compose logs results-bot</code> why it stopped.
        </p>
      ) : bot.state === 'trouble' ? (
        <Notice tone="warning">{bot.problem}</Notice>
      ) : (
        <p className="small">
          {at} reads the results group{bot.member === 'administrator' || bot.member === 'creator' ? ' as an admin' : ''} and answers each PDF: counted, and for which
          teachers, or why not.
        </p>
      )}
      <p className="small muted">
        {bot.state !== 'off' && <>Last heard from {ago(bot.seen_at)}. Last report read {ago(bot.report_at)}. </>}
        In the group, <code>/status{bot.username ? `@${bot.username}` : ''}</code> asks the bot itself.
      </p>
    </section>
  );
}

function Thresholds({ s }: { s: SatSettings }) {
  const save = useSatSaveThresholds();
  const [v, setV] = useState<SatThresholds>(s.thresholds);
  const valid = (n: number) => n >= 200 && n <= 800 && n % 10 === 0;
  const changed = v.math !== s.thresholds.math || v.english !== s.thresholds.english;
  return (
    <section className="card stack" style={{ gap: 12 }}>
      <h2>Thresholds</h2>
      <p className="small muted">
        The score a subject needs to count for its teacher. Every result is kept; changing these changes the statistics at once.
        {s.updated_by && ` Last set by ${s.updated_by}.`}
      </p>
      <div className="grid-3" style={{ gridTemplateColumns: 'repeat(2, minmax(0, 1fr))' }}>
        {(['math', 'english'] as const).map((k) => (
          <div key={k} className="field">
            <label htmlFor={`sat-th-${k}`}>{k === 'math' ? 'Math' : 'Reading and Writing'}</label>
            <input
              id={`sat-th-${k}`}
              className="input tabular"
              type="number"
              min={200}
              max={800}
              step={10}
              value={v[k]}
              aria-invalid={!valid(v[k])}
              onChange={(e) => setV({ ...v, [k]: Number(e.target.value) })}
            />
          </div>
        ))}
      </div>
      {(!valid(v.math) || !valid(v.english)) && <span className="field-error">A threshold is 200 to 800, in tens.</span>}
      {save.isError && <ErrorNotice error={save.error} title="Not saved" />}
      <div className="toolbar">
        <button type="button" className="btn small" disabled={!changed || !valid(v.math) || !valid(v.english) || save.isPending} onClick={() => save.mutate(v)}>
          {save.isPending ? 'Saving…' : 'Save'}
        </button>
        {changed && (
          <button type="button" className="btn secondary small" onClick={() => setV(s.thresholds)}>
            Undo
          </button>
        )}
      </div>
    </section>
  );
}

/** Match again runs on the server: the card follows it while it goes, and
 * shows how the last one ended. */
function Rematch() {
  const status = useSatRematchRun();
  const start = useSatRematch();
  const run = status.data;
  const running = rematchRunning(run);
  const changed = (n: number) => (n === 0 ? 'Nothing changed' : `${plural(n, 'result')} changed`);
  return (
    <section className="card stack" style={{ gap: 12 }}>
      <h2>Match again</h2>
      <p className="small muted">
        Reads HolliHop afresh for the certificates waiting for a person, the ones not ours and the online ones: a student added to HolliHop since, a group
        corrected or an account linked to a teacher is found now. Whatever a person chose stays. It runs on the server, so this page can be left.
      </p>
      {start.isError && <ErrorNotice error={start.error} title="Didn’t start" />}
      {run?.state === 'reading' && <p className="small">Reading HolliHop: a minute or two.</p>}
      {run?.state === 'matching' && (
        <div className="stack" style={{ gap: 6 }}>
          <span className="small">
            Matching {run.done} of {run.total}
            {run.changed > 0 && `, ${plural(run.changed, 'result')} changed so far`}.
          </span>
          <span className="progress" style={{ width: '100%', margin: 0 }} role="progressbar" aria-label="Match again" aria-valuemin={0} aria-valuemax={run.total} aria-valuenow={run.done}>
            <span style={{ width: `${run.total > 0 ? (100 * run.done) / run.total : 0}%` }} />
          </span>
        </div>
      )}
      {run?.state === 'done' && (
        <Notice tone="success">
          {changed(run.changed)} among {plural(run.total, 'result')}. Finished {ago(run.finished_at)}.
        </Notice>
      )}
      {run?.state === 'failed' && (
        <Notice tone="error" title="Didn’t finish">
          {run.problem} {run.total > 0 && `${run.done} of ${run.total} were matched first; ${changed(run.changed).toLowerCase()}.`}
        </Notice>
      )}
      <div className="toolbar">
        <button type="button" className="btn small" disabled={running || start.isPending || status.isPending} onClick={() => start.mutate()}>
          {running ? 'Matching…' : 'Match again'}
        </button>
      </div>
    </section>
  );
}

function Merges({ s }: { s: SatSettings }) {
  const merge = useSatMerge();
  const [step, setStep] = useState<null | { id: number; name: string } | 'pick'>(null);
  return (
    <section className="card stack" style={{ gap: 12 }}>
      <div className="sat-card-head">
        <div>
          <h2>Teachers counted as one</h2>
          <p className="small muted">
            For a teacher HolliHop has twice: the first one’s results count for the second, and the first one’s portrait goes to the second unless they have
            their own.
          </p>
        </div>
        {step === null && (
          <button type="button" className="btn secondary small" onClick={() => setStep('pick')}>
            Add
          </button>
        )}
      </div>
      {merge.isError && <ErrorNotice error={merge.error} title="Not changed" />}
      {step !== null && (
        <div className="panel">
          <div className="sat-card-head">
            <b>{step === 'pick' ? 'The teacher to count as another' : `${step.name} counts as`}</b>
            <button type="button" className="btn secondary small" onClick={() => setStep(null)}>
              Cancel
            </button>
          </div>
          {step === 'pick' ? (
            <TeacherPicker key="from" onPick={(id, name) => setStep({ id, name })} />
          ) : (
            <TeacherPicker key="into" busy={merge.isPending} label="Find the teacher they are" onPick={(into) => merge.mutate({ id: step.id, into }, { onSuccess: () => setStep(null) })} />
          )}
        </div>
      )}
      {s.merges.length === 0 ? (
        <p className="small faint">None.</p>
      ) : (
        <div className="table-wrap">
          <table>
            <thead>
              <tr>
                <th>HolliHop’s teacher</th>
                <th>Counts as</th>
                <th>Set by</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {s.merges.map((m) => (
                <tr key={m.teacher_id}>
                  <td>{m.teacher_name}</td>
                  <td>
                    <b>{m.into_name}</b>
                  </td>
                  <td className="small muted">{m.set_by}</td>
                  <td className="num">
                    <button type="button" className="btn danger small" disabled={merge.isPending} onClick={() => merge.mutate({ id: m.teacher_id, into: null })}>
                      Count apart
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}

function Senders({ s }: { s: SatSettings }) {
  const set = useSatSetSender();
  const [open, setOpen] = useState<number | null>(null);
  const [done, setDone] = useState<string | null>(null);
  const change = (x: Sender, teacher: number | null, learn: boolean) => {
    setDone(null);
    set.mutate(
      { id: x.telegram_id, teacher, learn },
      {
        onSuccess: (d) => {
          setOpen(null);
          const now = d.senders.find((y) => y.telegram_id === x.telegram_id);
          const who = x.name || 'This account';
          const where = now?.teacher_name ? `now count for ${now.teacher_name}` : 'no longer count for a teacher';
          setDone(`${who}’s pictures with no name and online students ${where}. ${d.changed === 0 ? 'No result changed.' : `${plural(d.changed, 'result')} changed.`}`);
        },
      },
    );
  };
  return (
    <section className="card stack" style={{ gap: 12 }}>
      <div>
        <h2>Who posts whose results</h2>
        <p className="small muted">
          The Telegram accounts certificates came from, and the teacher each posts for: worked out from the account’s other results, or chosen here. A student
          HolliHop doesn’t have in a group before the test (not there at all, nobody alike enough, or joined later) counts for the account’s teacher as an online student, in the
          subject they teach (students HolliHop had in a group always go by their groups), and so does a picture in the group’s history with no name on it. A choice applies to the account’s results at once.
        </p>
      </div>
      {set.isError && <ErrorNotice error={set.error} title="Not changed" />}
      {done && <Notice tone="success" title="Saved">{done}</Notice>}
      {s.senders.length === 0 ? (
        <Empty>No accounts yet.</Empty>
      ) : (
        <div className="table-wrap">
          <table>
            <thead>
              <tr>
                <th>Account</th>
                <th className="num">Posts</th>
                <th>Their teacher</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {s.senders.map((x) => (
                <SenderRow
                  key={x.telegram_id}
                  x={x}
                  open={open === x.telegram_id}
                  onOpen={(o) => setOpen(o ? x.telegram_id : null)}
                  busy={set.isPending}
                  change={(teacher, learn) => change(x, teacher, learn)}
                />
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}

type Sender = SatSettings['senders'][number];

function SenderRow({
  x,
  open,
  onOpen,
  busy,
  change,
}: {
  x: Sender;
  open: boolean;
  onOpen: (open: boolean) => void;
  busy: boolean;
  change: (teacher: number | null, learn: boolean) => void;
}) {
  return (
    <>
      <tr>
        <td>{x.name || <span className="faint">No name</span>}</td>
        <td className="num">{x.posts}</td>
        <td>
          {x.teacher_name ? <b>{x.teacher_name}</b> : <span className="faint">Nobody</span>}
          <div className="small muted">{x.learned ? 'Worked out from their results' : 'Chosen by a person'}</div>
        </td>
        <td className="num">
          <div className="toolbar" style={{ justifyContent: 'flex-end' }}>
            <button type="button" className="btn secondary small" onClick={() => onOpen(!open)}>
              {open ? 'Close' : 'Change'}
            </button>
            {!x.learned && (
              <button
                type="button"
                className="btn secondary small"
                disabled={busy}
                title="Forget this choice and work the teacher out from the account’s results again"
                onClick={() => change(null, true)}
              >
                Forget the choice
              </button>
            )}
            {x.teacher_id != null && (
              <button type="button" className="btn danger small" disabled={busy} onClick={() => change(null, false)}>
                Nobody
              </button>
            )}
          </div>
        </td>
      </tr>
      {open && (
        <tr>
          <td colSpan={4}>
            <TeacherPicker busy={busy} label={`Whose results ${x.name || 'this account'} posts`} onPick={(teacher) => change(teacher, false)} />
          </td>
        </tr>
      )}
    </>
  );
}
