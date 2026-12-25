import { ShieldAlert } from 'lucide-react';
import { useState } from 'react';

import {
  useArenaMessage,
  useArenaModeration,
  useArenaMutes,
  useArenaRemoved,
  useArenaReports,
  useCloseArenaReport,
  useDecideText,
  useUnmute,
  useWaitingTexts,
  type ArenaRemoved,
  type ArenaReport,
} from '../api/hooks';
import { Empty, ErrorNotice, Loading, Notice, PageIcon } from '../components/ui';
import { msg, t, tn } from '../i18n';
import { dateTime } from '../lib/dates';

// The Arena's moderation (spec 33): what students reported, what the
// automatic check (Claude) made of each report and did about it, the chat
// messages taken down, and who can't write for now. Everything the check did
// can be undone here.

const REASON: Record<string, string> = { rude: msg('Rude'), cheating: msg('Cheating'), spam: msg('Spam'), name: msg('Their name'), other: msg('Something else') };

// The automatic check's categories: the panel's words for them.
const CATEGORY: Record<string, string> = {
  insult: msg('Insult'),
  harassment: msg('Harassment'),
  hate: msg('Hate'),
  sexual: msg('Sexual'),
  violence: msg('Violence or threats'),
  self_harm: msg('Self-harm'),
  profanity: msg('Swearing'),
  drugs: msg('Drugs, alcohol or betting'),
  spam: msg('Spam or advertising'),
  personal_info: msg('Contact details'),
  cheating: msg('Leaked answers'),
  impersonation: msg('Pretends to be staff'),
  other: msg('Other'),
};

const WHERE: Record<string, string> = { global: msg('Global chat'), match: msg('A match’s chat'), direct: msg('A direct chat') };

/** A known word in the panel's language, else the value as it came. */
const word = (table: Record<string, string>, key: string) => (table[key] ? t(table[key]) : key);

type Tab = 'open' | 'closed' | 'waiting' | 'removed' | 'muted';

const TAB: Record<Tab, string> = { open: msg('Open reports'), closed: msg('Closed'), waiting: msg('Waiting for a person'), removed: msg('Taken down'), muted: msg('Muted') };

export function ArenaPage() {
  const [tab, setTab] = useState<Tab>('open');
  const state = useArenaModeration();
  const open = useArenaReports('open');
  const closed = useArenaReports('closed');
  const waiting = useWaitingTexts();
  const removed = useArenaRemoved();
  const mutes = useArenaMutes();
  const counts: Record<Tab, number | undefined> = { open: open.data?.length, closed: closed.data?.length, waiting: waiting.data?.length, removed: removed.data?.length, muted: mutes.data?.length };

  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>
            <PageIcon icon={ShieldAlert} />
            {t('Arena moderation')}
          </h1>
          <p className="muted">
            {t('Students’ reports from the Arena, what the automatic check made of them, the chat messages it took down, and who can’t write for now. Anything it did can be undone.')}
          </p>
        </div>
        <div className="seg" role="tablist" aria-label={t('What to show')} style={{ maxWidth: '100%', overflowX: 'auto' }}>
          {(['open', 'closed', 'waiting', 'removed', 'muted'] as const).map((k) => (
            <button key={k} role="tab" aria-selected={tab === k} className={tab === k ? 'on' : ''} onClick={() => setTab(k)}>
              {t(TAB[k])}
              {counts[k] != null && <span className="count">{counts[k]}</span>}
            </button>
          ))}
        </div>
      </div>

      {state.data &&
        (state.data.on ? (
          <p className="small muted">
            {t('The automatic check is on, with {model}. Chat messages reach others once it passes them; names, cup names and shared decks are checked too.', { model: state.data.model })}
          </p>
        ) : (
          <Notice tone="warning" title={t('The automatic check is off')}>
            {t('Nothing students write is checked, and reports wait here for a person. It turns on when {key} is set on the server ({doc}).', { key: 'ANTHROPIC_API_KEY', doc: 'DEPLOY.md, Automatic moderation' })}
          </Notice>
        ))}

      {tab === 'open' || tab === 'closed' ? (
        <Reports query={tab === 'open' ? open : closed} closedTab={tab === 'closed'} />
      ) : tab === 'waiting' ? (
        <WaitingTexts query={waiting} />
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
  if (!ai) return <span className="small faint">{r.resolved_at ? t('Not checked') : t('Being checked')}</span>;
  if (ai.action === 'not_judged') return <span className="small faint">{t('Not for the check: a person decides on cheating.')}</span>;
  if (ai.action === 'withheld') return <span className="small faint">{t('Not checked: its writer doesn’t let the AI read it. Please look at it yourself.')}</span>;
  if (ai.action === 'already') return <span className="small faint">{t('Already taken down.')}</span>;
  const did =
    ai.action === 'removed'
      ? t('Took the message down.')
      : ai.action === 'renamed'
        ? t('Renamed the cup (was “{name}”) and unlisted it.', { name: ai.before ?? '' })
        : ai.action === 'undone'
          ? t('Undone by the office.')
          : '';
  return (
    <div>
      <div className="toolbar" style={{ marginBottom: 4 }}>
        {!ai.checked ? (
          <span className="chip plain">{t('Couldn’t check')}</span>
        ) : ai.allowed ? (
          <span className="chip success">{t('Looks fine')}</span>
        ) : (
          <span className={`chip ${ai.category === 'self_harm' || ai.severity === 'high' ? 'danger' : 'warning'}`}>{word(CATEGORY, ai.category)}</span>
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
        <div className="small report-text">“{m.body || t('(deleted)')}”</div>
        <div className="small faint">
          {m.author ? `${m.author.name}${m.author.username ? ` (${m.author.username})` : ''}` : t('Someone gone')}, {word(WHERE, m.where)}, {dateTime(m.created_at)}
        </div>
        {m.review === 'removed' && <div className="small muted">{m.removed_by === 'office' ? t('Taken down by the office') : t('Taken down')}</div>}
      </div>
    );
  }
  if (r.player) {
    return (
      <div>
        <div>{r.player.name}</div>
        <div className="small faint">
          {[
            r.player.username && t('Shown as {username}', { username: r.player.username }),
            r.player.kind === 'teacher' ? t('teacher {id}', { id: r.player.person_id }) : t('student {id}', { id: r.player.person_id }),
          ]
            .filter(Boolean)
            .join(', ')}
        </div>
      </div>
    );
  }
  if (r.cup) {
    return (
      <div>
        <div>{t('Cup “{name}”', { name: r.cup.name })}</div>
        <div className="small faint">{r.cup.public ? t('Code {code}, listed', { code: r.cup.code }) : t('Code {code}, unlisted', { code: r.cup.code })}</div>
      </div>
    );
  }
  return <span className="small faint">{t('Gone')}</span>;
}

function Reports({ query, closedTab }: { query: ReturnType<typeof useArenaReports>; closedTab: boolean }) {
  const close = useCloseArenaReport();
  const message = useArenaMessage();
  if (query.isPending) return <Loading />;
  if (query.isError) return <ErrorNotice error={query.error} title={t('Couldn’t load the reports')} />;
  if (query.data.length === 0)
    return (
      <div className="table-wrap">
        <Empty>{closedTab ? t('Nothing closed yet.') : t('Nothing open. Reports students send from the Arena show up here; the check closes the clear ones itself.')}</Empty>
      </div>
    );
  return (
    <>
      {(close.isError || message.isError) && <ErrorNotice error={close.error ?? message.error} title={t('Couldn’t change it')} />}
      <div className="table-wrap">
        <table>
          <thead>
            <tr>
              <th>{t('Sent|when')}</th>
              <th>{t('About')}</th>
              <th>{t('Report')}</th>
              <th>{t('The check')}</th>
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
                    <span className="chip plain">{word(REASON, r.reason)}</span>
                    {r.note && <div className="small report-text">“{r.note}”</div>}
                    <div className="small faint">{r.reporter ? t('by {name}|reporter', { name: r.reporter.name }) : t('by someone gone')}</div>
                  </td>
                  <td style={{ maxWidth: 320 }}>
                    <Verdict r={r} />
                  </td>
                  <td className="nowrap">
                    {r.resolved_at ? (
                      <div className="toolbar">
                        <span className="small muted">
                          {r.resolved_by === 'ai' ? t('The check') : r.resolved_by}
                          <div className="faint">{dateTime(r.resolved_at)}</div>
                        </span>
                        {undoable && (
                          <button className="btn secondary small" disabled={busy} onClick={() => close.mutate({ id: r.id, undo: true })}>
                            {t('Undo')}
                          </button>
                        )}
                      </div>
                    ) : (
                      <div className="toolbar">
                        {r.message && r.message.review !== 'removed' && !r.message.deleted && (
                          <button className="btn secondary small" disabled={busy} onClick={() => message.mutate({ id: r.message!.id, action: 'remove' }, { onSuccess: () => close.mutate({ id: r.id, undo: false }) })}>
                            {t('Take down')}
                          </button>
                        )}
                        <button className="btn small" disabled={busy} onClick={() => close.mutate({ id: r.id, undo: false })}>
                          {t('Close')}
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

const TEXT: Record<string, string> = { username: msg('Username'), first_name: msg('First name'), last_name: msg('Last name'), cup_name: msg('Cup name'), deck: msg('Word deck') };

function WaitingTexts({ query }: { query: ReturnType<typeof useWaitingTexts> }) {
  const decide = useDecideText();
  if (query.isPending) return <Loading />;
  if (query.isError) return <ErrorNotice error={query.error} title={t('Couldn’t load the texts')} />;
  return (
    <>
      <p className="small muted">
        {t('Some people don’t let the AI read what they write. Their new names, cup names and shared decks wait here, and other people see them once you accept them.')}
      </p>
      {decide.isError && <ErrorNotice error={decide.error} title={t('Couldn’t change it')} />}
      {query.data.length === 0 ? (
        <div className="table-wrap">
          <Empty>{t('Nothing is waiting.')}</Empty>
        </div>
      ) : (
        <div className="table-wrap">
          <table>
            <thead>
              <tr>
                <th>{t('Sent|when')}</th>
                <th>{t('Writer')}</th>
                <th>{t('Text')}</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {query.data.map((w) => {
                const busy = decide.isPending && decide.variables?.id === w.id;
                return (
                  <tr key={w.id}>
                    <td className="small muted nowrap">{dateTime(w.created_at)}</td>
                    <td className="nowrap">
                      {w.person.last_name} {w.person.first_name}
                      <div className="small faint">{w.person.kind === 'teacher' ? t('teacher {id}', { id: w.person.id }) : t('student {id}', { id: w.person.id })}</div>
                    </td>
                    <td>
                      <span className="chip plain">{word(TEXT, w.kind)}</span>
                      <div className="small report-text">{w.text}</div>
                    </td>
                    <td className="nowrap">
                      <div className="toolbar">
                        <button className="btn small" disabled={busy} onClick={() => decide.mutate({ id: w.id, accept: true, text: w.text })}>
                          {t('Accept|text')}
                        </button>
                        <button className="btn secondary small" disabled={busy} onClick={() => decide.mutate({ id: w.id, accept: false, text: w.text })}>
                          {t('Refuse|text')}
                        </button>
                      </div>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
    </>
  );
}

function Removed({ query }: { query: ReturnType<typeof useArenaRemoved> }) {
  const message = useArenaMessage();
  if (query.isPending) return <Loading />;
  if (query.isError) return <ErrorNotice error={query.error} title={t('Couldn’t load the messages')} />;
  if (query.data.length === 0)
    return (
      <div className="table-wrap">
        <Empty>{t('Nothing taken down in the last two weeks.')}</Empty>
      </div>
    );
  const harm = query.data.filter((m) => m.category === 'self_harm');
  return (
    <>
      {harm.length > 0 && (
        <Notice
          tone="error"
          title={
            harm.length === 1
              ? t('A message suggests a student may hurt themselves')
              : tn(harm.length, '{n} message suggests a student may hurt themselves', '{n} messages suggest a student may hurt themselves')
          }>
          {t('They are marked Self-harm below. Please make sure someone at the school checks on the student today.')}
        </Notice>
      )}
      {message.isError && <ErrorNotice error={message.error} title={t('Couldn’t put it back')} />}
      <div className="table-wrap">
        <table>
          <thead>
            <tr>
              <th>{t('Taken down')}</th>
              <th>{t('Writer')}</th>
              <th>{t('Message')}</th>
              <th>{t('Why')}</th>
              <th />
            </tr>
          </thead>
          <tbody>
            {query.data.map((m: ArenaRemoved) => (
              <tr key={m.id}>
                <td className="small muted nowrap">{m.reviewed_at ? dateTime(m.reviewed_at) : ''}</td>
                <td className="nowrap">
                  {m.author?.name ?? t('Someone gone')}
                  {m.author?.username && <div className="small faint">{m.author.username}</div>}
                </td>
                <td style={{ maxWidth: 360 }}>
                  <div className="small report-text">“{m.body}”</div>
                  <div className="small faint">{t('{where}, written {when}', { where: word(WHERE, m.where), when: dateTime(m.created_at) })}</div>
                </td>
                <td style={{ maxWidth: 300 }}>
                  <span className={`chip ${m.category === 'self_harm' ? 'danger' : 'warning'}`}>{word(CATEGORY, m.category ?? 'other')}</span>
                  {m.reason && <div className="small">{m.reason}</div>}
                  <div className="small faint">{m.removed_by === 'office' ? t('By the office') : t('By the check')}</div>
                </td>
                <td className="nowrap">
                  <button className="btn secondary small" disabled={message.isPending && message.variables?.id === m.id} onClick={() => message.mutate({ id: m.id, action: 'restore' })}>
                    {t('Put back')}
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
  if (query.isError) return <ErrorNotice error={query.error} title={t('Couldn’t load who is muted')} />;
  if (query.data.length === 0)
    return (
      <div className="table-wrap">
        <Empty>{t('Nobody is muted. Three messages taken down in a day mute a player for an hour, five for a day.')}</Empty>
      </div>
    );
  return (
    <>
      {unmute.isError && <ErrorNotice error={unmute.error} title={t('Couldn’t lift it')} />}
      <div className="table-wrap">
        <table>
          <thead>
            <tr>
              <th>{t('Player')}</th>
              <th>{t('Can write again')}</th>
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
                    {t('Lift')}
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
