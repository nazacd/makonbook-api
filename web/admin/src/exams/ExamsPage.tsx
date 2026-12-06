import { ClipboardCheck } from 'lucide-react';
import { Link, useNavigate } from 'react-router';

import { useExams } from '../api/hooks';
import { Empty, ErrorNotice, Loading, PageIcon } from '../components/ui';
import { dateTime } from '../lib/dates';
import { useNow } from '../lib/now';
import { KIND, SittingChip, sittingName } from './common';

// Mid-term and final exams (spec 35): set here for groups, sat on paper,
// checked by the teachers in the web app, published into the term grades.

export function ExamsPage() {
  const list = useExams();
  const navigate = useNavigate();
  const now = useNow();
  const rows = list.data?.exams ?? [];
  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>
            <PageIcon icon={ClipboardCheck} />
            Exams
          </h1>
          <p className="muted">Mid-term and final exams on paper. Teachers type the papers in; publishing a sitting writes its results into the term grades and tells the students.</p>
        </div>
        <Link className="btn" to="/exams/new">
          New exam
        </Link>
      </div>
      {list.isPending ? (
        <Loading />
      ) : list.isError ? (
        <ErrorNotice error={list.error} />
      ) : rows.length === 0 ? (
        <div className="table-wrap">
          <Empty>No exams yet. Set the first one: choose its groups, then add a sitting for each subject.</Empty>
        </div>
      ) : (
        <div className="table-wrap">
          <table>
            <thead>
              <tr>
                <th>Exam</th>
                <th>Groups</th>
                <th>Sittings</th>
              </tr>
            </thead>
            <tbody>
              {rows.map((e) => {
                const open = () => navigate(`/exams/${e.id}`);
                return (
                  <tr key={e.id} className="clickable" tabIndex={0} onClick={open} onKeyDown={(k) => (k.key === 'Enter' || k.key === ' ') && open()} aria-label={`${e.title}: open`}>
                    <td>
                      <b>{e.title}</b>
                      <div className="small muted">
                        {KIND[e.kind]}, {e.academic_year}
                      </div>
                    </td>
                    <td className="small">{e.groups.map((g) => g.name).join(', ')}</td>
                    <td>
                      {e.sessions.length === 0 ? (
                        <span className="small faint">None yet</span>
                      ) : (
                        <div className="stack" style={{ gap: 6 }}>
                          {e.sessions.map((s) => (
                            <div key={s.id} className="toolbar small" style={{ gap: 8 }}>
                              <span>{sittingName(s)}</span>
                              <span className="muted nowrap">{dateTime(s.starts_at)}</span>
                              <SittingChip s={s} now={now} />
                            </div>
                          ))}
                        </div>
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
