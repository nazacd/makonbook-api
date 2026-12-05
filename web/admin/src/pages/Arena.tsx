import { ShieldAlert } from 'lucide-react';
import { useState } from 'react';

import {
  useArenaMessage,
  useArenaModeration,
  useArenaMutes,
  useArenaRemoved,
  useArenaReports,
  useCloseArenaReport,
  useUnmute,
  type ArenaRemoved,
  type ArenaReport,
} from '../api/hooks';
import { Empty, ErrorNotice, Loading, Notice, PageIcon } from '../components/ui';
import { dateTime } from '../lib/dates';

// The Arena's moderation (spec 33): what students reported, what the
// automatic check (Claude) made of each report and did about it, the chat
// messages taken down, and who can't write for now. Everything the check did
// can be undone here.

const REASON: Record<string, string> = { rude: 'Rude', cheating: 'Cheating', spam: 'Spam', name: 'Their name', other: 'Something else' };

const CATEGORY: Record<string, string> = {
  insult: 'Insult',
  harassment: 'Harassment',
  hate: 'Hate',
  sexual: 'Sexual',
  violence: 'Violence or threats',
  self_harm: 'Self-harm',
  profanity: 'Swearing',
  drugs: 'Drugs, alcohol or betting',
  spam: 'Spam or advertising',
  personal_info: 'Contact details',
  cheating: 'Leaked answers',
  impersonation: 'Pretends to be staff',
  other: 'Other',
};

const WHERE: Record<string, string> = { global: 'Global chat', match: 'A match’s chat', direct: 'A direct chat' };

type Tab = 'open' | 'closed' | 'removed' | 'muted';

export function ArenaPage() {
  const [tab, setTab] = useState<Tab>('open');
  const state = useArenaModeration();
  const open = useArenaReports('open');
  const closed = useArenaReports('closed');
  const removed = useArenaRemoved();
  const mutes = useArenaMutes();
  const counts: Record<Tab, number | undefined> = { open: open.data?.length, closed: closed.data?.length, removed: removed.data?.length, muted: mutes.data?.length };
  const label: Record<Tab, string> = { open: 'Open reports', closed: 'Closed', removed: 'Taken down', muted: 'Muted' };

  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>
            <PageIcon icon={ShieldAlert} />
            Arena moderation
          </h1>
          <p className="muted">
            Students’ reports from the Arena, what the automatic check made of them, the chat messages it took down, and who can’t write for now. Anything it did can be undone.
          </p>
        </div>
        <div className="seg" role="tablist" aria-label="What to show" style={{ maxWidth: '100%', overflowX: 'auto' }}>
          {(['open', 'closed', 'removed', 'muted'] as const).map((t) => (
            <button key={t} role="tab" aria-selected={tab === t} className={tab === t ? 'on' : ''} onClick={() => setTab(t)}>
              {label[t]}
              {counts[t] != null && <span className="count">{counts[t]}</span>}
            </button>
          ))}
        </div>
      </div>

      {state.data &&
        (state.data.on ? (
          <p className="small muted">
            The automatic check is on, with {state.data.model}. Chat messages reach others once it passes them; names, cup names and shared decks are checked too.
          </p>
        ) : (
          <Notice tone="warning" title="The automatic check is off">
            Nothing students write is checked, and reports wait here for a person. It turns on when ANTHROPIC_API_KEY is set on the server (DEPLOY.md, Automatic moderation).
          </Notice>
        ))}

      {tab === 'open' || tab === 'closed' ? (
        <Reports query={tab === 'open' ? open : closed} closedTab={tab === 'closed'} />
      ) : tab === 'removed' ? (
        <Removed query={removed} />
      ) : (
        <Mutes query={mutes} />
      )}
    </div>
  );
}

function Verdict({ r }: { r: ArenaReport }) {
  const ai = r.ai;
  if (!ai) return <span className="small faint">{r.resolved_at ? 'Not checked' : 'Being checked'}</span>;
  if (ai.action === 'not_judged') return <span className="small faint">Not for the check: a person decides on cheating.</span>;
  if (ai.action === 'already') return <span className="small faint">Already taken down.</span>;
  const did = { removed: 'Took the message down.', renamed: `Renamed the cup (was “${ai.before ?? ''}”) and unlisted it.`, undone: 'Undone by the office.', none: '' }[ai.action] ?? '';
  return (
    <div>
      <div className="toolbar" style={{ marginBottom: 4 }}>
        {!ai.checked ? (
          <span className="chip plain">Couldn’t check</span>
        ) : ai.allowed ? (
          <span className="chip success">Looks fine</span>
        ) : (
          <span className={`chip ${ai.category === 'self_harm' || ai.severity === 'high' ? 'danger' : 'warning'}`}>{CATEGORY[ai.category] ?? ai.category}</span>
        )}
      </div>
      {ai.reason && <div className="small">{ai.reason}</div>}
      {did && <div className="small muted">{did}</div>}
    </div>
  );
}

function About({ r }: { r: ArenaReport }) {
  if (r.message) {
    const m = r.message;
    return (
      <div>
        <div className="small report-text">“{m.body || '(deleted)'}”</div>
        <div className="small faint">
          {m.author ? `${m.author.name}${m.author.username ? ` (${m.author.username})` : ''}` : 'Someone gone'}, {WHERE[m.where] ?? m.where}, {dateTime(m.created_at)}
        </div>
        {m.review === 'removed' && <div className="small muted">Taken down{m.removed_by === 'office' ? ' by the office' : ''}</div>}
      </div>
    );
  }
  if (r.player) {
    return (
      <div>
        <div>{r.player.name}</div>
        <div className="small faint">
          {r.player.username ? `Shown as ${r.player.username}, ` : ''}
          {r.player.kind === 'teacher' ? 'teacher' : 'student'} {r.player.person_id}
        </div>
      </div>
    );
  }
  if (r.cup) {
    return (
      <div>
        <div>Cup “{r.cup.name}”</div>
        <div className="small faint">
          Code {r.cup.code}, {r.cup.public ? 'listed' : 'unlisted'}
        </div>
      </div>
    );
  }
  return <span className="small faint">Gone</span>;
}

function Reports({ query, closedTab }: { query: ReturnType<typeof useArenaReports>; closedTab: boolean }) {
  const close = useCloseArenaReport();
  const message = useArenaMessage();
  if (query.isPending) return <Loading />;
  if (query.isError) return <ErrorNotice error={query.error} title="Couldn’t load the reports" />;
  if (query.data.length === 0)
    return (
      <div className="table-wrap">
        <Empty>{closedTab ? 'Nothing closed yet.' : 'Nothing open. Reports students send from the Arena show up here; the check closes the clear ones itself.'}</Empty>
      </div>
    );
  return (
    <>
      {(close.isError || message.isError) && <ErrorNotice error={close.error ?? message.error} title="Couldn’t change it" />}
      <div className="table-wrap">
        <table>
          <thead>
            <tr>
              <th>Sent</th>
              <th>About</th>
              <th>Report</th>
              <th>The check</th>
              <th />
            </tr>
          </thead>
          <tbody>
            {query.data.map((r) => {
              const busy = (close.isPending && close.variables?.id === r.id) || (message.isPending && message.variables?.id === r.message?.id);
              const undoable = r.ai && (r.ai.action === 'removed' || r.ai.action === 'renamed');
              return (
                <tr key={r.id}>
                  <td className="small muted nowrap">{dateTime(r.created_at)}</td>
                  <td>
                    <About r={r} />
                  </td>
                  <td>
                    <span className="chip plain">{REASON[r.reason] ?? r.reason}</span>
                    {r.note && <div className="small report-text">“{r.note}”</div>}
                    <div className="small faint">by {r.reporter?.name ?? 'someone gone'}</div>
                  </td>
                  <td style={{ maxWidth: 320 }}>
                    <Verdict r={r} />
                  </td>
                  <td className="nowrap">
                    {r.resolved_at ? (
                      <div className="toolbar">
                        <span className="small muted">
                          {r.resolved_by === 'ai' ? 'The check' : r.resolved_by}
                          <div className="faint">{dateTime(r.resolved_at)}</div>
                        </span>
                        {undoable && (
                          <button className="btn secondary small" disabled={busy} onClick={() => close.mutate({ id: r.id, undo: true })}>
                            Undo
                          </button>
                        )}
                      </div>
                    ) : (
                      <div className="toolbar">
                        {r.message && r.message.review !== 'removed' && !r.message.deleted && (
                          <button className="btn secondary small" disabled={busy} onClick={() => message.mutate({ id: r.message!.id, action: 'remove' }, { onSuccess: () => close.mutate({ id: r.id, undo: false }) })}>
                            Take down
                          </button>
                        )}
                        <button className="btn small" disabled={busy} onClick={() => close.mutate({ id: r.id, undo: false })}>
                          Close
                        </button>
                      </div>
                    )}
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
    </>
  );
}

function Removed({ query }: { query: ReturnType<typeof useArenaRemoved> }) {
  const message = useArenaMessage();
  if (query.isPending) return <Loading />;
  if (query.isError) return <ErrorNotice error={query.error} title="Couldn’t load the messages" />;
  if (query.data.length === 0)
    return (
      <div className="table-wrap">
        <Empty>Nothing taken down in the last two weeks.</Empty>
      </div>
    );
  const harm = query.data.filter((m) => m.category === 'self_harm');
  return (
    <>
      {harm.length > 0 && (
        <Notice tone="error" title={harm.length === 1 ? 'A message suggests a student may hurt themselves' : `${harm.length} messages suggest a student may hurt themselves`}>
          They are marked Self-harm below. Please make sure someone at the school checks on the student today.
        </Notice>
      )}
      {message.isError && <ErrorNotice error={message.error} title="Couldn’t put it back" />}
      <div className="table-wrap">
        <table>
          <thead>
            <tr>
              <th>Taken down</th>
              <th>Writer</th>
              <th>Message</th>
              <th>Why</th>
              <th />
            </tr>
          </thead>
          <tbody>
            {query.data.map((m: ArenaRemoved) => (
              <tr key={m.id}>
                <td className="small muted nowrap">{m.reviewed_at ? dateTime(m.reviewed_at) : ''}</td>
                <td className="nowrap">
                  {m.author?.name ?? 'Someone gone'}
                  {m.author?.username && <div className="small faint">{m.author.username}</div>}
                </td>
                <td style={{ maxWidth: 360 }}>
                  <div className="small report-text">“{m.body}”</div>
                  <div className="small faint">
                    {WHERE[m.where] ?? m.where}, written {dateTime(m.created_at)}
                  </div>
                </td>
                <td style={{ maxWidth: 300 }}>
                  <span className={`chip ${m.category === 'self_harm' ? 'danger' : 'warning'}`}>{CATEGORY[m.category ?? 'other'] ?? m.category}</span>
                  {m.reason && <div className="small">{m.reason}</div>}
                  <div className="small faint">{m.removed_by === 'office' ? 'By the office' : 'By the check'}</div>
                </td>
                <td className="nowrap">
                  <button className="btn secondary small" disabled={message.isPending && message.variables?.id === m.id} onClick={() => message.mutate({ id: m.id, action: 'restore' })}>
                    Put back
                  </button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </>
  );
}

function Mutes({ query }: { query: ReturnType<typeof useArenaMutes> }) {
  const unmute = useUnmute();
  if (query.isPending) return <Loading />;
  if (query.isError) return <ErrorNotice error={query.error} title="Couldn’t load who is muted" />;
  if (query.data.length === 0)
    return (
      <div className="table-wrap">
        <Empty>Nobody is muted. Three messages taken down in a day mute a player for an hour, five for a day.</Empty>
      </div>
    );
  return (
    <>
      {unmute.isError && <ErrorNotice error={unmute.error} title="Couldn’t lift it" />}
      <div className="table-wrap">
        <table>
          <thead>
            <tr>
              <th>Player</th>
              <th>Can write again</th>
              <th />
            </tr>
          </thead>
          <tbody>
            {query.data.map((m) => (
              <tr key={m.player.player_id}>
                <td>
                  {m.player.name}
                  {m.player.username && <div className="small faint">{m.player.username}</div>}
                </td>
                <td className="small muted">{dateTime(m.until)}</td>
                <td className="nowrap">
                  <button className="btn secondary small" disabled={unmute.isPending && unmute.variables === m.player.player_id} onClick={() => unmute.mutate(m.player.player_id)}>
                    Lift
                  </button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </>
  );
}
