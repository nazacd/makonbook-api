import { FileCheck2 } from 'lucide-react';
import { useEffect, useRef, useState } from 'react';
import { useNavigate, useSearchParams } from 'react-router';

import { useSatResults, type SatResult, type SatStatus } from '../api/hooks';
import { Empty, ErrorNotice, Loading, PageIcon } from '../components/ui';
import { branch } from '../lib/names';
import { MATCH, sittingName, STATUS, STATUS_ORDER, StatusChip, SUBJECT_SHORT, VALIDITY } from './common';
import { Improvements } from './Improvements';
import { pts } from './StatsPage';

// Every certificate collected (spec 37.8), newest sitting first, to check
// the ones waiting for a person and to correct any other; the students who
// sat more than once (Improvements) and the self-studied certificates, each
// a tab; and a teacher's certificates.

const PAGE = 50;

type View = 'improvements' | 'self_study';
const VIEWS: Record<View, { label: string; help: string }> = {
  improvements: { label: 'Improvements', help: 'Students who got a certificate more than once, and how their score moved.' },
  self_study: {
    label: 'Self-studies',
    help: 'Counted certificates with a subject that earns no points: the student had left our group more than 2 months before the test, or we taught them a month or less.',
  },
};

export function SatCertificatesPage() {
  const [params, setParams] = useSearchParams();
  const raw = params.get('status');
  const rawView = params.get('view');
  const view: View | '' = rawView && rawView in VIEWS ? (rawView as View) : '';
  const status: SatStatus | '' = !view && raw && raw in STATUS ? (raw as SatStatus) : '';
  const teacher = Math.max(0, Number(params.get('teacher')) || 0);
  const q = params.get('q') ?? '';
  const page = Math.max(0, Number(params.get('page')) || 0);
  const [typed, setTyped] = useState(q);
  const set = (next: { status?: SatStatus | ''; view?: View | ''; teacher?: number; q?: string; page?: number }) =>
    setParams(
      (p) => {
        for (const [k, v] of Object.entries({ status, view, teacher, q, page: 0, ...next })) {
          if (v === '' || v === 0) p.delete(k);
          else p.set(k, String(v));
        }
        return p;
      },
      { replace: true },
    );
  useEffect(() => {
    const t = setTimeout(() => typed.trim() !== q && set({ q: typed.trim() }), 300);
    return () => clearTimeout(t);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [typed]);
  // The tabs scroll sideways on a phone: keep the open one in view.
  const seg = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const box = seg.current;
    const on = box?.querySelector<HTMLElement>('button.on');
    if (!box || !on) return;
    if (on.offsetLeft < box.scrollLeft || on.offsetLeft + on.offsetWidth > box.scrollLeft + box.clientWidth) box.scrollLeft = on.offsetLeft - 12;
  }, [status, view]);
  // In Improvements the list is asked for its counts and teachers only.
  const better = view === 'improvements';
  const list = useSatResults(
    better ? { status: '', view: '', teacher, q: '', page: 0 } : { status, view: view === 'self_study' ? 'self_study' : '', teacher, q, page },
  );
  const navigate = useNavigate();
  const d = list.data;
  const counts = d?.statuses ?? {};
  const all = Object.values(counts).reduce((n, c) => n + c, 0);
  const pages = d ? Math.max(1, Math.ceil(d.total / PAGE)) : 1;
  const teachers = d?.teachers ?? [];
  const self = view === 'self_study';
  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>
            <PageIcon icon={FileCheck2} />
            Certificates
          </h1>
          <p className="muted">
            Every SAT report collected: from the results group by the bot, and the group’s history. Open one to see the file, choose the student or the teacher, or count it.
          </p>
        </div>
      </div>
      <div className="toolbar sat-filters">
        <div className="seg" role="group" aria-label="Status" ref={seg}>
          <button type="button" className={status === '' && !view ? 'on' : ''} aria-pressed={status === '' && !view} onClick={() => set({ status: '', view: '' })}>
            All<span className="count">{all}</span>
          </button>
          {STATUS_ORDER.map((s) => (
            <button key={s} type="button" className={status === s ? 'on' : ''} aria-pressed={status === s} onClick={() => set({ status: s, view: '' })} title={STATUS[s].help}>
              {STATUS[s].label}
              <span className="count">{counts[s] ?? 0}</span>
            </button>
          ))}
          <span className="seg-divider" aria-hidden />
          {(Object.keys(VIEWS) as View[]).map((v) => (
            <button key={v} type="button" className={view === v ? 'on' : ''} aria-pressed={view === v} onClick={() => set({ view: v, status: '' })} title={VIEWS[v].help}>
              {VIEWS[v].label}
              <span className="count">{d ? (v === 'improvements' ? d.views.improvements : d.views.self_study) : 0}</span>
            </button>
          ))}
        </div>
        <div className="sat-filter-pair">
          <label className="sat-teacher-filter">
            <span className="visually-hidden">Teacher</span>
            <select className="select" value={teacher || ''} onChange={(e) => set({ teacher: Number(e.target.value) || 0 })}>
              <option value="">Every teacher</option>
              {teacher > 0 && d && !teachers.some((t) => t.id === teacher) && <option value={teacher}>A teacher with no certificates</option>}
              {teachers.map((t) => (
                <option key={t.id} value={t.id}>
                  {t.name} ({t.results})
                </option>
              ))}
            </select>
          </label>
          <input className="input" type="search" placeholder="Find a student" aria-label="Find a student" value={typed} onChange={(e) => setTyped(e.target.value)} style={{ width: 240, maxWidth: '100%' }} />
        </div>
      </div>
      {view && <p className="small muted sat-view-help">{VIEWS[view].help}</p>}
      {better ? (
        <Improvements teacher={teacher} q={q} page={page} onPage={(n) => set({ page: n })} />
      ) : list.isPending ? (
        <Loading />
      ) : list.isError ? (
        <ErrorNotice error={list.error} />
      ) : d!.results.length === 0 ? (
        <div className="table-wrap">
          <Empty>
            {q
              ? 'No certificate with that name.'
              : status === 'review'
                ? 'Nothing waits for a person.'
                : self
                  ? 'Every counted certificate here was studied for with us.'
                  : 'No certificates here.'}
          </Empty>
        </div>
      ) : (
        <>
          <div className={`table-wrap${list.isPlaceholderData ? ' sat-refetching' : ''}`}>
            <table>
              <thead>
                <tr>
                  <th>Student</th>
                  <th>Sitting</th>
                  <th className="num">Total</th>
                  <th className="num">R&amp;W</th>
                  <th className="num">Math</th>
                  {!self && <th>File</th>}
                  <th>Credited to</th>
                  <th>{self ? 'Why no points' : 'Status'}</th>
                </tr>
              </thead>
              <tbody>
                {d!.results.map((r) => {
                  const open = () => navigate(`/results/certificates/${r.id}`);
                  return (
                    <tr key={r.id} className="clickable" tabIndex={0} onClick={open} onKeyDown={(k) => (k.key === 'Enter' || k.key === ' ') && open()}>
                      <td>
                        <Names r={r} />
                      </td>
                      <td className="nowrap">{sittingName(r.test_date)}</td>
                      <td className="num">{r.total ? <b>{r.total}</b> : <span className="faint">not shown</span>}</td>
                      <td className="num">{r.reading_writing || ''}</td>
                      <td className="num">{r.math || ''}</td>
                      {!self && (
                        <td>
                          <span className={`chip ${VALIDITY[r.validity].tone}`}>{VALIDITY[r.validity].label}</span>
                        </td>
                      )}
                      <td className="small">
                        <Credits r={r} every={self} />
                      </td>
                      <td className={self ? 'small' : undefined}>{self ? <WhyNot r={r} /> : <StatusChip status={r.status} />}</td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
          {pages > 1 && (
            <div className="toolbar" style={{ justifyContent: 'space-between' }}>
              <button type="button" className="btn secondary small" disabled={page === 0} onClick={() => set({ page: page - 1 })}>
                Newer
              </button>
              <span className="small muted tabular">
                Page {page + 1} of {pages}
              </span>
              <button type="button" className="btn secondary small" disabled={page + 1 >= pages} onClick={() => set({ page: page + 1 })}>
                Older
              </button>
            </div>
          )}
        </>
      )}
    </div>
  );
}

/** Each subject that earns no points because the student studied on their
 * own, and why: "Math: left the group 5 months before the test". */
function WhyNot({ r }: { r: SatResult }) {
  const lines = r.credits.filter((c) => !c.earns && c.score > 0);
  if (lines.length === 0) return <span className="faint">Earns</span>;
  return (
    <>
      {lines.map((c) => (
        <div key={c.subject}>
          <b>{SUBJECT_SHORT[c.subject]}:</b> {c.why_not}
        </div>
      ))}
    </>
  );
}

/** The student as HolliHop names them, and the certificate's name when it differs. */
function Names({ r }: { r: SatResult }) {
  const paper = r.paper_name.trim();
  if (!r.student_name) return paper ? <b>{paper}</b> : <span className="faint">No name on it</span>;
  return (
    <>
      <b>{r.student_name}</b>
      {paper && paper.toLowerCase() !== r.student_name.toLowerCase() && <div className="small muted">On the certificate: {paper}</div>}
    </>
  );
}

/** Who each subject is credited to: the subjects that earn points, or
 * `every` subject with a score. */
function Credits({ r, every }: { r: SatResult; every?: boolean }) {
  if (r.student_id == null && r.match !== 'online') return <span className="muted">{MATCH[r.match]}</span>;
  const shown = r.credits.filter((c) => (every ? c.score > 0 : c.reaches));
  if (shown.length === 0) return <span className="faint">No points</span>;
  return (
    <div className="sat-credits">
      {shown.map((c) => (
        <span key={c.subject} className="sat-subject">
          <i style={{ background: `var(--sat-${c.subject})` }} aria-hidden />
          {c.shares.length > 0 ? (
            <span>
              {c.shares.map((s, i) => (
                <span key={s.teacher_id}>
                  {i > 0 && ', '}
                  {s.teacher_name} <span className="small muted tabular">{pts(s.points)}</span>
                </span>
              ))}
            </span>
          ) : (
            c.teacher_name ||
            (c.office_id != null ? (
              <span className="muted">No teacher, {c.office_name ? branch(c.office_name) : 'a place'}</span>
            ) : (
              <span className="faint">No teacher found</span>
            ))
          )}
        </span>
      ))}
    </div>
  );
}
