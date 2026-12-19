import { FileCheck2 } from 'lucide-react';
import { useEffect, useState } from 'react';
import { useNavigate, useSearchParams } from 'react-router';

import { useSatResults, type SatResult, type SatStatus } from '../api/hooks';
import { Empty, ErrorNotice, Loading, PageIcon } from '../components/ui';
import { branch } from '../lib/names';
import { MATCH, sittingName, STATUS, STATUS_ORDER, StatusChip, VALIDITY } from './common';
import { pts } from './StatsPage';

// Every certificate collected (spec 37.8), newest sitting first, to check
// the ones waiting for a person and to correct any other.

const PAGE = 50;

export function SatCertificatesPage() {
  const [params, setParams] = useSearchParams();
  const raw = params.get('status');
  const status: SatStatus | '' = raw && raw in STATUS ? (raw as SatStatus) : '';
  const q = params.get('q') ?? '';
  const page = Math.max(0, Number(params.get('page')) || 0);
  const [typed, setTyped] = useState(q);
  const set = (next: { status?: SatStatus | ''; q?: string; page?: number }) =>
    setParams(
      (p) => {
        for (const [k, v] of Object.entries({ status, q, page: 0, ...next })) {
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
  const list = useSatResults(status, q, page);
  const navigate = useNavigate();
  const d = list.data;
  const counts = d?.statuses ?? {};
  const all = Object.values(counts).reduce((n, c) => n + c, 0);
  const pages = d ? Math.max(1, Math.ceil(d.total / PAGE)) : 1;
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
        <div className="seg" role="group" aria-label="Status">
          <button type="button" className={status === '' ? 'on' : ''} aria-pressed={status === ''} onClick={() => set({ status: '' })}>
            All<span className="count">{all}</span>
          </button>
          {STATUS_ORDER.map((s) => (
            <button key={s} type="button" className={status === s ? 'on' : ''} aria-pressed={status === s} onClick={() => set({ status: s })} title={STATUS[s].help}>
              {STATUS[s].label}
              <span className="count">{counts[s] ?? 0}</span>
            </button>
          ))}
        </div>
        <input className="input" type="search" placeholder="Find a student" aria-label="Find a student" value={typed} onChange={(e) => setTyped(e.target.value)} style={{ width: 240, maxWidth: '100%' }} />
      </div>
      {list.isPending ? (
        <Loading />
      ) : list.isError ? (
        <ErrorNotice error={list.error} />
      ) : d!.results.length === 0 ? (
        <div className="table-wrap">
          <Empty>{q ? 'No certificate with that name.' : status === 'review' ? 'Nothing waits for a person.' : 'No certificates here.'}</Empty>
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
                  <th>File</th>
                  <th>Credited to</th>
                  <th>Status</th>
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
                      <td>
                        <span className={`chip ${VALIDITY[r.validity].tone}`}>{VALIDITY[r.validity].label}</span>
                      </td>
                      <td className="small">
                        <Credits r={r} />
                      </td>
                      <td>
                        <StatusChip status={r.status} />
                      </td>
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

function Credits({ r }: { r: SatResult }) {
  if (r.student_id == null && r.match !== 'online') return <span className="muted">{MATCH[r.match]}</span>;
  const shown = r.credits.filter((c) => c.reaches);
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
