import { Banknote, ChevronRight } from 'lucide-react';
import { Link, useSearchParams } from 'react-router';

import { useSatBonuses, type Place, type SatBonusItem, type SatBonusTable, type SatBonusTeacher } from '../api/hooks';
import { isEverywhere, PlaceFilter, placeName, readPlace, writePlace } from '../components/PlaceFilter';
import { Empty, ErrorNotice, Notice, PageIcon } from '../components/ui';
import { t, tn } from '../i18n';
import { isDate, plainDate } from '../lib/dates';
import { branch, properName } from '../lib/names';
import placeholder from './art/placeholder.jpg';
import { som, SUBJECT, Waiting } from './common';
import { Kpi } from './StatsPage';
import { SubjectTag } from './TeacherPage';

// The teachers' bonuses (spec 37.11): one SAT date at a time, the newest by
// default, switched by the certificates' dates. Each student's top score in a
// subject pays one teacher, never split; a score that earns no points pays
// nothing and is listed apart with why. Every row opens its certificate,
// where the student and the teacher can be corrected.

export function SatBonusesPage() {
  const [params, setParams] = useSearchParams();
  const raw = params.get('date');
  const date = isDate(raw) ? raw : '';
  const place = readPlace(params);
  const q = useSatBonuses(date, place);
  const set = (next: { date?: string; place?: Place }) =>
    setParams(
      (p) => {
        const d = next.date ?? date;
        if (d) p.set('date', d);
        else p.delete('date');
        writePlace(p, next.place ?? place);
        return p;
      },
      { replace: true },
    );
  const d = q.data;
  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>
            <PageIcon icon={Banknote} />
            {t('Bonuses')}
          </h1>
          <p className="muted">{t('What each teacher earns for their students’ top scores of one SAT date. Open a result to correct its student or teacher.')}</p>
        </div>
      </div>
      {d && d.dates.length > 0 && (
        <div className="toolbar sat-filters">
          <label>
            <span className="visually-hidden">{t('SAT date')}</span>
            <select className="select" value={d.date} onChange={(e) => set({ date: e.target.value })}>
              {d.dates.map((x) => (
                <option key={x.date} value={x.date}>
                  {plainDate(x.date)}, {tn(x.results, '{n} result', '{n} results')}
                </option>
              ))}
            </select>
          </label>
          <PlaceFilter place={d.place} options={d.places} onChange={(next) => set({ place: next })} />
        </div>
      )}
      {q.isPending ? (
        <Waiting reason={q.failureReason} />
      ) : q.isError ? (
        <ErrorNotice error={q.error} />
      ) : d!.dates.length === 0 ? (
        <div className="table-wrap">
          <Empty>{t('No SAT results are counted yet.')}</Empty>
        </div>
      ) : (
        <Page d={d!} />
      )}
    </div>
  );
}

function Page({ d }: { d: NonNullable<ReturnType<typeof useSatBonuses>['data']> }) {
  const count = d.teachers.reduce((n, t) => n + t.items.length, 0);
  const place = isEverywhere(d.place) ? '' : placeName(d.place, d.places);
  const date = plainDate(d.date);
  return (
    <>
      <div className="sat-kpis sat-bonus-kpis">
        <Kpi
          hero
          value={som(d.total)}
          label={place ? t('Bonuses of {date} in {place}', { date, place }) : t('Bonuses of {date}', { date })}
          note={count > 0 ? `${tn(count, '{n} top score', '{n} top scores')}, ${tn(d.teachers.length, '{n} teacher', '{n} teachers')}` : t('No top score pays a bonus.')}
        />
        <Kpi
          value={d.no_teacher.length}
          label={t('No teacher to pay')}
          note={d.no_teacher.length > 0 ? t('{amount} waits for its teacher', { amount: som(d.no_teacher.reduce((n, it) => n + it.amount, 0)) }) : t('Every bonus has its teacher')}
        />
        <Kpi value={d.unpaid.length} label={t('Without a bonus')} note={d.unpaid.length > 0 ? t('Listed below, with why') : t('Every top score pays')} />
      </div>
      {d.waiting > 0 && (
        <Notice tone="warning" title={tn(d.waiting, '{n} certificate of this date still waits for a person', '{n} certificates of this date still wait for a person')}>
          {tn(d.waiting, 'Its bonus is added once it is counted.', 'Their bonuses are added once they are counted.')}{' '}
          <Link to="/results/certificates?status=review">{tn(d.waiting, 'Check it', 'Check them')}</Link>
        </Notice>
      )}
      {d.no_teacher.length > 0 && (
        <section className="card stack" style={{ gap: 10 }}>
          <h2>{t('No teacher to pay')}</h2>
          <p className="small muted">{t('These top scores count for a place with no teacher. Open each to choose its teacher, and the bonus goes to them.')}</p>
          <Items items={d.no_teacher} />
        </section>
      )}
      {d.teachers.length === 0 ? (
        <div className="table-wrap">
          <Empty>{place ? t('No teacher earns a bonus on this date in {place}.', { place }) : t('No teacher earns a bonus on this date.')}</Empty>
        </div>
      ) : (
        <div className="sat-bonus-grid">
          {d.teachers.map((t) => (
            <Teacher key={t.id} t={t} />
          ))}
        </div>
      )}
      {d.unpaid.length > 0 && (
        <section className="card stack" style={{ gap: 10 }}>
          <h2>{t('Top scores without a bonus')}</h2>
          <p className="small muted">
            {t(
              'They count in the statistics for the teacher who taught the student last, with no points and no bonus: the student had left the subject’s group more than 2 months before the test, or nobody taught them the subject for more than a month.',
            )}
          </p>
          <Items items={d.unpaid} unpaid />
        </section>
      )}
      <Table table={d.table} />
    </>
  );
}

function Teacher({ t: x }: { t: SatBonusTeacher }) {
  return (
    <section className="card sat-bonus-card">
      <header>
        <img className="sat-portrait" src={x.photo_url ?? placeholder} alt="" loading="lazy" decoding="async" />
        <div>
          <Link to={`/results/teachers/${x.id}`} className="sat-bonus-name">
            {properName(x.name)}
          </Link>
          <span className="small muted">{x.offices.map(branch).join(', ') || t('No branch')}</span>
          <b className="sat-bonus-total tabular">{som(x.total)}</b>
        </div>
      </header>
      <Items items={x.items} />
    </section>
  );
}

/** Rows of top scores, each to its certificate. */
function Items({ items, unpaid = false }: { items: SatBonusItem[]; unpaid?: boolean }) {
  return (
    <ul className="sat-bonus-items">
      {items.map((it) => (
        <li key={`${it.result_id}-${it.subject}`}>
          <Link to={`/results/certificates/${it.result_id}`}>
            <span className="sat-bonus-who">
              <b>{properName(it.student)}</b>
              <span className="small muted">
                {unpaid ? [it.teacher && properName(it.teacher), it.why].filter(Boolean).join(', ') : [it.group, it.office && branch(it.office)].filter(Boolean).join(', ')}
              </span>
            </span>
            <SubjectTag subject={it.subject} />
            <b className="tabular sat-bonus-score">{it.score}</b>
            {!unpaid && <span className="tabular sat-bonus-amount">{som(it.amount)}</span>}
            <ChevronRight size={16} aria-hidden className="faint" />
          </Link>
        </li>
      ))}
    </ul>
  );
}

/** The bonus table the page uses, folded. */
function Table({ table }: { table: SatBonusTable }) {
  return (
    <details className="card sat-how">
      <summary>
        <b>{t('How bonuses are paid')}</b>
      </summary>
      <div className="stack" style={{ gap: 10, marginTop: 10 }}>
        <p className="small muted">
          {t(
            'Each student’s top score of the date in a subject pays one teacher, never split: the teacher who taught them last, if for more than a month (else the one before). In a subject split between teachers, the bonus goes to the share chosen on the certificate. A score pays nothing when the student had left the subject’s group more than 2 months before the test. Every sitting pays in full, even when a later score takes its points. The Online department has no bonuses: neither its students nor those HolliHop doesn’t have. The table is set in Results settings.',
          )}
        </p>
        <div className="sat-pair">
          {(['english', 'math'] as const).map((k) => (
            <div key={k} className="table-wrap">
              <table>
                <caption className="visually-hidden">{t(SUBJECT[k])}</caption>
                <thead>
                  <tr>
                    <th>{t(SUBJECT[k])}</th>
                    <th className="num">{t('Bonus')}</th>
                  </tr>
                </thead>
                <tbody>
                  {table[k].length === 0 ? (
                    <tr>
                      <td colSpan={2} className="muted">
                        {t('No bonus')}
                      </td>
                    </tr>
                  ) : (
                    table[k].map((r, i) => {
                      const next = table[k][i + 1];
                      return (
                        <tr key={r.score}>
                          <td className="tabular">
                            {!next
                              ? r.score < 800
                                ? t('{score} and up', { score: r.score })
                                : r.score
                              : next.score === r.score + 10
                                ? r.score
                                : `${r.score}–${next.score - 10}`}
                          </td>
                          <td className="num tabular">{som(r.amount)}</td>
                        </tr>
                      );
                    })
                  )}
                </tbody>
              </table>
            </div>
          ))}
        </div>
      </div>
    </details>
  );
}
