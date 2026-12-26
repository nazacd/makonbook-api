import { CircleAlert } from 'lucide-react';
import { Link } from 'react-router';

import type { Schemas } from '../api/client';
import { useDataQuality, useMe, useMergeWebAccount, useSayTeacherPhone } from '../api/hooks';
import { Empty, ErrorNotice, Loading, Notice, OfficeSelect, useOfficeParam, PageIcon } from '../components/ui';
import { andList, msg, t, tx } from '../i18n';
import { dateTime, shortDate } from '../lib/dates';

type GroupIssue = Schemas['GroupIssue'];

const PHONE: Record<string, string> = {
  phone_missing: msg('No phone number'),
  phone_invalid: msg('Phone number isn’t valid'),
  phone_duplicate: msg('Phone number shared'),
  self_account_conflict: msg('Phone number of a web account'),
  phone_shared: msg('Somebody else has it too'),
  phone_refused: msg('The office said it isn’t theirs'),
  parent_phone_missing: msg('No parent’s number'),
  parent_phone_shared: msg('One parent’s number on many students'),
  support_account_conflict: msg('Phone number of a support teacher’s account'),
};

/** Who else has a teacher's number, with the name when this admin may read it. */
const HOLDER: Record<string, { named: string; unnamed: string }> = {
  teacher: { named: msg('the teacher {name}'), unnamed: msg('another teacher') },
  employee: { named: msg('the employee {name}'), unnamed: msg('another employee') },
  student: { named: msg('the student {name}'), unnamed: msg('a student') },
  parent: { named: msg('a parent of {name}'), unnamed: msg('a parent') },
  account: { named: msg('the web account of {name}'), unnamed: msg('a web account') },
};

function holder(h: { kind: string; name: string | null }): string {
  const w = HOLDER[h.kind];
  if (!w) return h.name ?? h.kind;
  return h.name ? t(w.named, { name: h.name }) : t(w.unnamed);
}

/** A phone problem in the panel's language; an unknown kind as it is. */
function phoneProblem(kind: string): string {
  const label = PHONE[kind];
  return label ? t(label) : kind;
}

function problem(g: GroupIssue): { label: string; detail: string; fix: string } {
  if (g.kind === 'no_teacher') {
    return g.fired_teacher
      ? {
          label: t('Teacher fired'),
          detail: t('Lessons are still scheduled, but the only teacher on the schedule is fired.'),
          fix: t('Put the new teacher on the schedule, or close the group.'),
        }
      : {
          label: t('No teacher'),
          detail: t('Lessons are scheduled, but no teacher is on the schedule.'),
          fix: t('Add the teacher to the schedule, or close the group.'),
        };
  }
  return {
    label: t('No students'),
    detail: g.last_attended
      ? t('Nobody is on the list; the last lesson anyone attended was {date}.', { date: shortDate(g.last_attended) })
      : t('Nobody is on the list, and the group isn’t new.'),
    fix: t('If it has finished, end its schedule in HolliHop. If not, add its students.'),
  };
}

// What admins should fix in HolliHop: groups, then people's phone numbers.
// MakonBook only reads HolliHop; each fix shows here after the next sync
// (within 15 minutes).
export function IssuesPage() {
  const [officeId, setOfficeId] = useOfficeParam();
  const data = useDataQuality(officeId);
  const groups = data.data?.groups ?? [];
  const all = data.data?.issues ?? [];
  // A student without a parent's number signs in all the same: their own list.
  const people = all.filter((i) => !i.kind.startsWith('parent_phone'));
  const parents = all.filter((i) => i.kind.startsWith('parent_phone'));
  const numbers = data.data?.parent_numbers;
  const silent = data.data?.teachers_without_phone ?? [];
  const said = data.data?.said_phones ?? [];
  const family = data.data?.family_phones ?? [];
  const without = data.data?.without_attendance;
  const confirm = useSayTeacherPhone();
  const canMerge = !!useMe().data?.rights.includes('merge_accounts');
  const merge = useMergeWebAccount();
  type Issue = (typeof people)[number];
  const confirmMerge = (i: Issue) => {
    const who = `${i.last_name} ${i.first_name}`;
    const what =
      i.person_kind === 'teacher'
        ? t('Its Google, Telegram and email sign-ins and its photo move to the teacher {who}. Its student work (practice, vocabulary, roadmap) is deleted: a teacher has none.', { who })
        : t('Its sign-ins, photo and everything it did (practice, vocabulary, roadmap) move to the student {who}.', { who });
    const ask = t('Merge the web account with {phone} into {who}?', { phone: i.phone, who });
    const after = t(
      'The web account is removed and {phone} signs {who} in from now on (with their own password, or the last 4 digits of the number if they never set one).',
      { phone: i.phone, who },
    );
    if (window.confirm(`${ask}\n\n${t('Only if they are the same person.')} ${what} ${after}`))
      merge.mutate(i.id);
  };

  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>
            <PageIcon icon={CircleAlert} />
            {t('HolliHop issues')}</h1>
          <p className="muted">{t('Fix these in HolliHop; they clear here after the next sync, within 15 minutes.')}</p>
        </div>
        <div className="toolbar">
          <OfficeSelect value={officeId} onChange={setOfficeId} />
        </div>
      </div>

      {merge.isError && <ErrorNotice error={merge.error} title={t('Not merged')} />}
      {merge.isSuccess && <Notice tone="success">{t('Merged. The number signs them in now.')}</Notice>}
      {data.isPending ? (
        <Loading />
      ) : data.isError ? (
        <ErrorNotice error={data.error} title={t('Couldn’t load the issues')} />
      ) : (
        <>
          <section className="stack" style={{ gap: 10 }}>
            <div>
              <h2>
                {t('Groups to fix')} <span className="faint tabular">{groups.length}</span>
              </h2>
              <p className="small muted" style={{ margin: '4px 0 0' }}>
                {tx('Groups with lessons still scheduled that nobody can take attendance for. They’re left out of {lessons}. Most are finished groups whose schedule was never closed.', {
                  lessons: <Link to="/lessons">{t('Lessons')}</Link>,
                })}
              </p>
            </div>
            <div className="table-wrap">
              <table>
                <thead>
                  <tr>
                    <th>{t('Group')}</th>
                    <th>{t('Problem')}</th>
                    <th>{t('Teacher')}</th>
                    <th>{t('What to do')}</th>
                    <th>{t('Next lesson')}</th>
                  </tr>
                </thead>
                <tbody>
                  {groups.map((g) => {
                    const p = problem(g);
                    return (
                      <tr key={g.group_id}>
                        <td>
                          {g.group_name}
                          <div className="small faint">
                            {[g.office, g.individual ? t('Individual') : t('Group'), g.schedule_since && t('since {date}', { date: shortDate(g.schedule_since) })]
                              .filter(Boolean)
                              .join(', ')}
                          </div>
                        </td>
                        <td>
                          <span className="chip warning">{p.label}</span>
                        </td>
                        <td>{g.teachers.join(', ') || <span className="faint">—</span>}</td>
                        <td className="small">
                          <div className="muted">{p.detail}</div>
                          <div>{p.fix}</div>
                        </td>
                        <td className="small muted nowrap">{shortDate(g.next_lesson)}</td>
                      </tr>
                    );
                  })}
                  {groups.length === 0 && (
                    <tr>
                      <td colSpan={5}>
                        <Empty>{t('Every group with lessons has a teacher and students.')}</Empty>
                      </td>
                    </tr>
                  )}
                </tbody>
              </table>
            </div>
          </section>

          <section className="stack" style={{ gap: 10 }}>
            <div>
              <h2>
                {t('People who can’t sign in')} <span className="faint tabular">{people.length}</span>
              </h2>
              <p className="small muted" style={{ margin: '4px 0 0' }}>
                {t('Students and teachers whose phone number in HolliHop is missing, invalid, or shared with someone else.')}
              </p>
            </div>
            <div className="table-wrap">
              <table>
                <thead>
                  <tr>
                    <th>{t('Person')}</th>
                    <th>{t('Problem')}</th>
                    <th>{t('Phone in HolliHop')}</th>
                    <th>{t('Details')}</th>
                    <th>{t('Since')}</th>
                  </tr>
                </thead>
                <tbody>
                  {people.map((i) => (
                    <tr key={i.id}>
                      <td>
                        {i.last_name} {i.first_name}
                        <div className="small faint">
                          {i.person_kind === 'student' ? t('Student, HolliHop id {id}', { id: i.person_id }) : t('Teacher, HolliHop id {id}', { id: i.person_id })}
                        </div>
                      </td>
                      <td>
                        <span className="chip warning">{phoneProblem(i.kind)}</span>
                      </td>
                      <td className="tabular">{i.phone || <span className="faint">—</span>}</td>
                      <td className="small muted">
                        {i.detail}
                        {i.kind === 'self_account_conflict' && canMerge && (
                          <div style={{ marginTop: 6 }}>
                            <button className="btn small secondary" disabled={merge.isPending} onClick={() => confirmMerge(i)}>
                              {merge.isPending && merge.variables === i.id ? t('Merging…') : t('Same person: merge accounts')}
                            </button>
                          </div>
                        )}
                      </td>
                      <td className="small muted nowrap">{shortDate(i.since.slice(0, 10))}</td>
                    </tr>
                  ))}
                  {people.length === 0 && (
                    <tr>
                      <td colSpan={5}>
                        <Empty>{t('Everyone’s phone number is fine.')}</Empty>
                      </td>
                    </tr>
                  )}
                </tbody>
              </table>
            </div>
          </section>

          <section className="stack" style={{ gap: 10 }}>
            <div>
              <h2>
                {t('Parents’ numbers to fix')} <span className="faint tabular">{parents.length}</span>
              </h2>
              <p className="small muted" style={{ margin: '4px 0 0' }}>
                {t('Parents without a number get no SMS or Telegram message when the support teacher marks homework not done, and neither does a number on more than 5 students. Put each parent’s own mobile number in the student’s contact persons in HolliHop.')}
              </p>
              {numbers && (
                <p className="small" style={{ margin: '4px 0 0' }}>
                  {t('HolliHop’s “the system may use this mobile”: yes for {yes} parents’ numbers, no for {no}, not said for {unsaid}. For now messages go to all of them.', {
                    yes: numbers.allowed,
                    no: numbers.not_allowed,
                    unsaid: numbers.not_said,
                  })}
                </p>
              )}
            </div>
            <div className="table-wrap">
              <table>
                <thead>
                  <tr>
                    <th>{t('Student')}</th>
                    <th>{t('Problem')}</th>
                    <th>{t('Details')}</th>
                    <th>{t('Since')}</th>
                  </tr>
                </thead>
                <tbody>
                  {parents.map((i) => (
                    <tr key={i.id}>
                      <td>
                        {i.last_name} {i.first_name}
                        <div className="small faint">{t('Student, HolliHop id {id}', { id: i.person_id })}</div>
                      </td>
                      <td>
                        <span className="chip warning">{phoneProblem(i.kind)}</span>
                      </td>
                      <td className="small muted">{i.detail}</td>
                      <td className="small muted nowrap">{shortDate(i.since.slice(0, 10))}</td>
                    </tr>
                  ))}
                  {parents.length === 0 && (
                    <tr>
                      <td colSpan={4}>
                        <Empty>{t('Every student has a parent’s number.')}</Empty>
                      </td>
                    </tr>
                  )}
                </tbody>
              </table>
            </div>
          </section>

          <section className="stack" style={{ gap: 10 }}>
            <div>
              <h2>
                {t('Teachers parents can’t call')} <span className="faint tabular">{silent.length}</span>
              </h2>
              <p className="small muted" style={{ margin: '4px 0 0' }}>
                {t('Parents see each teacher’s phone number in the app. A number that somebody else at the school has too isn’t shown. If it is the teacher’s all the same, say so here. If not, correct it in HolliHop, or put their own number on the Employees page.')}
              </p>
            </div>
            <div className="table-wrap">
              <table>
                <thead>
                  <tr>
                    <th>{t('Teacher')}</th>
                    <th>{t('Problem')}</th>
                    <th>{t('Phone in HolliHop')}</th>
                    <th>{t('Groups')}</th>
                  </tr>
                </thead>
                <tbody>
                  {silent.map((i) => (
                    <tr key={i.id}>
                      <td>
                        {i.name}
                        <div className="small faint">{t('Teacher, HolliHop id {id}', { id: i.id })}</div>
                      </td>
                      <td>
                        <span className="chip warning">{phoneProblem(i.kind)}</span>
                        {i.others.length > 0 && <div className="small muted">{andList([...new Set(i.others.map(holder))])}</div>}
                      </td>
                      <td className="tabular">
                        {i.phone || <span className="faint">—</span>}
                        {i.others.length > 0 &&
                          i.numbers.map((n) => (
                            <div key={n} style={{ marginTop: 6 }}>
                              {i.numbers.length > 1 && <div className="small">{n}</div>}
                              <button
                                className="btn small secondary"
                                disabled={confirm.isPending}
                                onClick={() => {
                                  if (window.confirm(t('Is {phone} really {name}’s own number? All parents of their students will see it.', { phone: n, name: i.name }))) confirm.mutate({ id: i.id, phone: n, theirs: true });
                                }}>
                                {t('It is the teacher’s')}
                              </button>
                            </div>
                          ))}
                      </td>
                      <td className="small muted">{i.groups}</td>
                    </tr>
                  ))}
                  {silent.length === 0 && (
                    <tr>
                      <td colSpan={4}>
                        <Empty>{t('Parents can call every teacher.')}</Empty>
                      </td>
                    </tr>
                  )}
                </tbody>
              </table>
            </div>
            {confirm.isError && <ErrorNotice error={confirm.error} title={t('Couldn’t save')} />}
            {family.length > 0 && (
              <div className="stack" style={{ gap: 6 }}>
                <p className="small muted" style={{ margin: 0 }}>
                  {t('Parents see these, though a student with the teacher’s surname, or that student’s parent, has the number too. Look whether one is really somebody else’s, such as the other parent’s:')}
                </p>
                {family.map((x) => (
                  <div key={x.id} className="toolbar small" style={{ alignItems: 'center' }}>
                    <span>
                      {x.name}, <span className="tabular">{x.phone}</span>
                    </span>
                    <span className="faint">{andList([...new Set(x.others.map(holder))])}</span>
                    <button className="btn small secondary" disabled={confirm.isPending} onClick={() => confirm.mutate({ id: x.id, phone: x.phone, theirs: false })}>
                      {t('It isn’t the teacher’s')}
                    </button>
                  </div>
                ))}
              </div>
            )}
            {said.length > 0 && (
              <div className="stack" style={{ gap: 6 }}>
                <p className="small muted" style={{ margin: 0 }}>
                  {t('What the office said of numbers:')}
                </p>
                {said.map((x) => (
                  <div key={x.id} className="toolbar small" style={{ alignItems: 'center' }}>
                    <span>
                      {x.name}, <span className="tabular">{x.phone}</span>
                    </span>
                    <span className={`chip ${x.theirs ? 'success' : 'plain'}`}>{x.theirs ? t('The teacher’s') : t('Not the teacher’s')}</span>
                    <span className="faint">{t('{name}, {when}', { name: x.by, when: dateTime(x.at) })}</span>
                    <button className="btn small secondary" disabled={confirm.isPending} onClick={() => confirm.mutate({ id: x.id, phone: x.phone, theirs: null })}>
                      {t('Take back')}
                    </button>
                  </div>
                ))}
              </div>
            )}
          </section>

          {without && (
            <section className="stack" style={{ gap: 10 }}>
              <div>
                <h2>
                  {t('Groups without attendance in the app')} <span className="faint tabular">{without.groups.length}</span>
                </h2>
                <p className="small muted" style={{ margin: '4px 0 0' }}>
                  {t('They had lessons in the last {days} days, and nobody took the attendance in the app. Their parents see only the absences set in HolliHop, never that the child came.', { days: without.days })}
                  {without.of > 0 && ' ' + t('{n} of {all} groups with lessons.', { n: without.groups.length, all: without.of })}
                </p>
              </div>
              <div className="table-wrap">
                <table>
                  <thead>
                    <tr>
                      <th>{t('Group')}</th>
                      <th>{t('Branch')}</th>
                      <th>{t('Lessons')}</th>
                      <th>{t('Absences in HolliHop')}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {without.groups.map((g) => (
                      <tr key={g.id}>
                        <td>
                          {g.name} {g.online && <span className="chip plain">{t('Online')}</span>}
                        </td>
                        <td className="small muted">{g.office || '—'}</td>
                        <td className="tabular">{g.lessons}</td>
                        <td className="tabular">{g.absences}</td>
                      </tr>
                    ))}
                    {without.groups.length === 0 && (
                      <tr>
                        <td colSpan={4}>
                          <Empty>{t('Every group with lessons has attendance in the app.')}</Empty>
                        </td>
                      </tr>
                    )}
                  </tbody>
                </table>
              </div>
            </section>
          )}
        </>
      )}
    </div>
  );
}
