import { LifeBuoy } from 'lucide-react';
import { useEffect, useState, type FormEvent } from 'react';
import { Link, useNavigate, useSearchParams } from 'react-router';

import { useAddSupportAccount, useAddSupportTeacher, useSamePhone, useSettleSamePhone, useSupportCandidates, useSupportTeachers, type SupportSamePhone } from '../api/hooks';
import { Empty, ErrorNotice, Loading, Notice, PageIcon } from '../components/ui';
import { msg, num, t, tx } from '../i18n';
import { AboutFields, BranchAndSubjects, FIELDS, recordInput, Stars, subjectsText, type SupportRecord } from './common';
import { PhoneNotice } from './PhoneNotice';

// The support teachers (spec 36.1): HolliHop has no mark for one, so the
// office chooses them among HolliHop's teachers, or makes an account for one
// HolliHop has no card for (36.6), each for one branch; a branch admin only
// for their own.

export function SupportTeachersPage() {
  const list = useSupportTeachers();
  const navigate = useNavigate();
  const [params] = useSearchParams();
  const [adding, setAdding] = useState(params.get('add') === 'new');
  // Those switched off come last.
  const rows = [...(list.data?.teachers ?? [])].sort((a, b) => Number(a.off) - Number(b.off));
  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>
            <PageIcon icon={LifeBuoy} />
            {t('Support teachers')}
          </h1>
          <p className="muted">
            {t(
              'Teachers who give support lessons to their branch’s students. Choose them among HolliHop’s teachers, or add someone HolliHop doesn’t list. Students ask for a topic; the support teacher plans a session for it.',
            )}
          </p>
        </div>
        {!adding && (
          <button className="btn" onClick={() => setAdding(true)}>
            {t('Add a support teacher')}
          </button>
        )}
      </div>
      {adding && <Add start={params.get('add') === 'new' ? 'new' : 'hollihop'} onClose={() => setAdding(false)} />}
      <SamePhone />
      {list.isPending ? (
        <Loading />
      ) : list.isError ? (
        <ErrorNotice error={list.error} />
      ) : rows.length === 0 ? (
        <div className="table-wrap">
          <Empty>{t('No support teachers in your branches yet.')}</Empty>
        </div>
      ) : (
        <div className="table-wrap">
          <table>
            <thead>
              <tr>
                <th>{t('Teacher')}</th>
                <th>{t('Branch')}</th>
                <th>{t('Subjects')}</th>
                <th className="num">{t('Waiting|requests')}</th>
                <th className="num">{t('Planned')}</th>
                <th className="num">{t('Held')}</th>
                <th>{t('Rating')}</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {rows.map((x) => {
                const open = () => navigate(`/support/teachers/${x.id}`);
                return (
                  <tr key={x.id} className="clickable" tabIndex={0} onClick={open} onKeyDown={(k) => (k.key === 'Enter' || k.key === ' ') && open()} aria-label={t('{name}: open', { name: x.name })}>
                    <td>
                      <b>{x.name}</b> {x.made_here && <span className="chip accent">{t('Added here')}</span>}
                      {!x.portrait && !x.off && <span className="chip plain">{t('No public photo')}</span>}
                      {x.headline && <div className="small muted">{x.headline}</div>}
                    </td>
                    <td>{x.office.name}</td>
                    <td className="small">{subjectsText(x.subjects)}</td>
                    <td className="num">{x.waiting}</td>
                    <td className="num">{x.planned}</td>
                    <td className="num">{x.done}</td>
                    <td className="small">
                      {x.ratings > 0 ? (
                        <>
                          <Stars value={x.average} /> <span className="tabular">{num(x.average, { minimumFractionDigits: 1, maximumFractionDigits: 1 })}</span>{' '}
                          <span className="faint">({x.ratings})</span>
                        </>
                      ) : (
                        <span className="faint">{t('None yet')}</span>
                      )}
                    </td>
                    <td>
                      {x.off ? (
                        <span className="chip plain">{t('Switched off')}</span>
                      ) : !x.employed ? (
                        <span className="chip danger">{t('Left HolliHop')}</span>
                      ) : x.active ? (
                        <span className="chip success">{t('On')}</span>
                      ) : (
                        <span className="chip plain">{t('Off')}</span>
                      )}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}

/** The two ways to add: HolliHop's teacher, or an account made here. */
function Add({ start, onClose }: { start: 'hollihop' | 'new'; onClose: () => void }) {
  const [way, setWay] = useState(start);
  return (
    <div className="panel">
      <div className="toolbar" style={{ justifyContent: 'space-between' }}>
        <h2 style={{ margin: 0 }}>{t('Add a support teacher')}</h2>
        <button className="btn secondary small" onClick={onClose}>
          {t('Close')}
        </button>
      </div>
      <div>
        <div className="seg" role="group" aria-label={t('Add a support teacher')}>
          <button type="button" className={way === 'hollihop' ? 'on' : ''} aria-pressed={way === 'hollihop'} onClick={() => setWay('hollihop')}>
            {t('From HolliHop')}
          </button>
          <button type="button" className={way === 'new' ? 'on' : ''} aria-pressed={way === 'new'} onClick={() => setWay('new')}>
            {t('New support teacher')}
          </button>
        </div>
      </div>
      {way === 'hollihop' ? <FromHolliHop /> : <NewAccount />}
    </div>
  );
}

const EMPTY: SupportRecord = { office: 0, subjects: ['english', 'math'], headline: '', bio: '', languages: '', room: '', link: '', notice: 2 };

/** Someone HolliHop has no card for: they sign in with the phone. */
function NewAccount() {
  const options = useSupportCandidates('');
  const make = useAddSupportAccount();
  const choose = useAddSupportTeacher();
  const navigate = useNavigate();
  const [first, setFirst] = useState('');
  const [last, setLast] = useState('');
  const [phone, setPhone] = useState('+998 ');
  const [record, setRecord] = useState(EMPTY);
  if (options.isPending) return <Loading />;
  if (options.isError) return <ErrorNotice error={options.error} />;
  const offices = options.data.offices;
  if (offices.length === 0) return <Notice tone="warning">{t('You have no branch to add support teachers to.')}</Notice>;
  const value = { ...record, office: record.office || offices[0]!.id };
  const opened = { onSuccess: (d: { profile: { id: number } }) => void navigate(`/support/teachers/${d.profile.id}`) };
  const submit = (e: FormEvent) => {
    e.preventDefault();
    choose.reset();
    make.mutate({ first_name: first, last_name: last, phone, ...recordInput(value, true) }, opened);
  };
  return (
    <form className="stack" style={{ gap: 14 }} onSubmit={submit}>
      <p className="small muted" style={{ margin: 0 }}>
        {t('For a support teacher HolliHop doesn’t list, because they have no students of their own. They sign in with their phone; the first password is its last 4 digits.')}
      </p>
      <div className="grid-2" style={FIELDS}>
        <div className="field">
          <label htmlFor="n-first">{t('First name')}</label>
          <input id="n-first" className="input" required autoFocus maxLength={60} value={first} onChange={(e) => setFirst(e.target.value)} />
        </div>
        <div className="field">
          <label htmlFor="n-last">{t('Last name')}</label>
          <input id="n-last" className="input" required maxLength={60} value={last} onChange={(e) => setLast(e.target.value)} />
        </div>
        <div className="field">
          <label htmlFor="n-phone">{t('Phone')}</label>
          <input id="n-phone" className="input" type="tel" required value={phone} onChange={(e) => setPhone(e.target.value)} />
        </div>
      </div>
      <BranchAndSubjects value={value} onChange={setRecord} offices={offices} />
      <details>
        <summary className="small">{t('What students read about them (optional)')}</summary>
        <div className="stack" style={{ gap: 14, marginTop: 12 }}>
          <AboutFields value={value} onChange={setRecord} />
        </div>
      </details>
      {make.isError && (
        <PhoneNotice error={make.error} title={t('Not added')}>
          {(teacher) => (
            <button type="button" className="btn small" disabled={choose.isPending} onClick={() => choose.mutate({ teacher_id: teacher.id, ...recordInput(value, true) }, opened)}>
              {t('Choose {name} from HolliHop', { name: teacher.name })}
            </button>
          )}
        </PhoneNotice>
      )}
      {choose.isError && <ErrorNotice error={choose.error} title={t('Not added')} />}
      <div className="toolbar">
        <button className="btn" type="submit" disabled={make.isPending || record.subjects.length === 0}>
          {make.isPending ? t('Saving…') : t('Add|support teacher')}
        </button>
        {record.subjects.length === 0 && <span className="small muted">{t('Choose at least one subject.')}</span>}
      </div>
    </form>
  );
}

const WHY: Record<SupportSamePhone['reason'], string> = {
  name: msg('The name isn’t exactly the same in HolliHop. If they are one person, join them; otherwise correct the phone in HolliHop or on the account.'),
  branch: msg('The same name, but this teacher works in another branch, so they weren’t joined by themselves. If they are one person, join them; otherwise correct the phone in HolliHop or on the account.'),
  student: msg('A student’s phone in HolliHop. Correct it in HolliHop or on the account.'),
  shared: msg('Several people in HolliHop have this phone. Correct it there first.'),
  failed: msg('The same name, but joining them by itself went wrong. Try to join them here; if it fails again, tell the developer.'),
};

/** Accounts made here whose number a HolliHop person has too: someone decides. */
function SamePhone() {
  const q = useSamePhone();
  const settle = useSettleSamePhone();
  const navigate = useNavigate();
  const pairs = q.data?.pairs ?? [];
  if (q.isError) return <ErrorNotice error={q.error} />;
  if (pairs.length === 0) return null;
  const person = (p: SupportSamePhone) => p.name ?? t('Someone of another branch');
  return (
    <div className="panel">
      <h2>
        {t('Same phone')} <span className="muted tabular">{pairs.length}</span>
      </h2>
      <p className="small muted" style={{ margin: 0 }}>
        {t('These support teachers were added here, and HolliHop now has someone with the same phone. The phone signs in the support teacher; the person in HolliHop can’t sign in until this is settled.')}
      </p>
      {settle.isError && <ErrorNotice error={settle.error} title={t('Not changed')} />}
      <div className="table-wrap">
        <table>
          <thead>
            <tr>
              <th>{t('Added here')}</th>
              <th>{t('In HolliHop')}</th>
              <th>{t('Phone')}</th>
              <th>{t('What to do')}</th>
              <th />
            </tr>
          </thead>
          <tbody>
            {pairs.map((p) => (
              <tr key={p.id}>
                <td>
                  <Link to={`/support/teachers/${p.account.id}`}>{p.account.name}</Link>
                  <div className="small faint">{p.switched_off ? t('{branch}, switched off', { branch: p.office.name }) : p.office.name}</div>
                </td>
                <td>
                  {person(p)}
                  {p.person_id !== null && (
                    <div className="small faint">{p.kind === 'teacher' ? t('Teacher, HolliHop id {id}', { id: p.person_id }) : t('Student, HolliHop id {id}', { id: p.person_id })}</div>
                  )}
                </td>
                <td className="small nowrap tabular">{p.phone}</td>
                <td className="small muted">
                  {!p.can_decide
                    ? t('They aren’t in your branches, so a manager decides whether they are one person: ask a manager.')
                    : p.left_by
                    ? t('{who} said they are two people: correct the phone in HolliHop or on the account.', { who: p.left_by })
                    : p.switched_off
                      ? t('The account is switched off, so the person in HolliHop signs in as usual. If they are one person, join them to keep the history.')
                      : t(WHY[p.reason])}
                </td>
                <td className="nowrap">
                  <div className="toolbar" style={{ gap: 8, flexWrap: 'nowrap' }}>
                    {p.can_join && (
                      <button
                        className="btn small"
                        disabled={settle.isPending}
                        onClick={() =>
                          window.confirm(
                            t('Join {account} and {person}? The password, lessons, checks and teachers of the account become {person}’s in HolliHop. This can’t be undone.', {
                              account: p.account.name,
                              person: person(p),
                            }),
                          ) && settle.mutate({ id: p.id, join: true }, { onSuccess: (id) => id !== null && void navigate(`/support/teachers/${id}`) })
                        }>
                        {t('One person: join')}
                      </button>
                    )}
                    {p.can_decide && !p.left_by && (
                      <button className="btn secondary small" disabled={settle.isPending} onClick={() => settle.mutate({ id: p.id, join: false })}>
                        {t('Two people')}
                      </button>
                    )}
                  </div>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );
}

function FromHolliHop() {
  const [q, setQ] = useState('');
  const [debounced, setDebounced] = useState('');
  useEffect(() => {
    const timer = setTimeout(() => setDebounced(q.trim()), 250);
    return () => clearTimeout(timer);
  }, [q]);
  const found = useSupportCandidates(debounced);
  const add = useAddSupportTeacher();
  const navigate = useNavigate();
  const offices = found.data?.offices ?? [];
  const [office, setOffice] = useState<Record<number, number>>({});
  const mine = new Set(offices.map((o) => o.id));
  const officeOf = (c: { id: number; offices: { id: number }[] }) => office[c.id] ?? c.offices.find((o) => mine.has(o.id))?.id ?? offices[0]?.id ?? 0;
  return (
    <>
      <p className="small muted" style={{ margin: 0 }}>
        {t(
          'HolliHop’s working teachers who aren’t support teachers yet. You see the ones teaching in your branches and the ones teaching no group. They help the students of the branch you choose.',
        )}
      </p>
      <input
        className="input"
        type="search"
        autoFocus
        placeholder={t('Find a teacher by name')}
        value={q}
        onChange={(e) => setQ(e.target.value)}
        aria-label={t('Find a teacher')}
        style={{ maxWidth: 360 }}
      />
      {add.isError && <ErrorNotice error={add.error} title={t('Not added')} />}
      {found.isPending ? (
        <Loading />
      ) : found.isError ? (
        <ErrorNotice error={found.error} />
      ) : offices.length === 0 ? (
        <Notice tone="warning">{t('You have no branch to add support teachers to.')}</Notice>
      ) : found.data.candidates.length === 0 ? (
        <Empty>{debounced ? t('Nobody by that name.') : t('No teacher to add.')}</Empty>
      ) : (
        <div className="table-wrap" style={{ maxHeight: 420, overflow: 'auto' }}>
          <table>
            <thead>
              <tr>
                <th>{t('Teacher')}</th>
                <th>{t('Teaches at')}</th>
                <th>{t('Support teacher of')}</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {found.data.candidates.map((c) => (
                <tr key={c.id}>
                  <td>
                    <b>{c.name}</b>
                    <div className="small faint">HolliHop {c.id}</div>
                  </td>
                  <td className="small">{c.offices.length > 0 ? c.offices.map((o) => o.name).join(', ') : <span className="faint">{t('No group now')}</span>}</td>
                  <td>
                    <select className="select" value={officeOf(c)} aria-label={t('{name}: branch', { name: c.name })} onChange={(e) => setOffice({ ...office, [c.id]: Number(e.target.value) })}>
                      {offices.map((o) => (
                        <option key={o.id} value={o.id}>
                          {o.name}
                        </option>
                      ))}
                    </select>
                  </td>
                  <td className="num">
                    <button
                      className="btn small"
                      disabled={add.isPending}
                      onClick={() =>
                        add.mutate(
                          { teacher_id: c.id, office_id: officeOf(c), active: true, notice_hours: 2, subjects: [] },
                          { onSuccess: (d) => void navigate(`/support/teachers/${d.profile.id}`) },
                        )
                      }>
                      {t('Add')}
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      <p className="small muted" style={{ margin: 0 }}>
        {tx('Not in the list? If HolliHop has no card for them, choose “New support teacher” above; a teacher of another branch is added by that branch’s admin, or by a manager. See also {topics}.', {
          topics: <Link to="/support/topics">{t('the topics')}</Link>,
        })}
      </p>
    </>
  );
}
