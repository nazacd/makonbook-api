import { Activity } from 'lucide-react';

import { useActivityReport } from '../api/hooks';
import { ErrorNotice, Loading, PageIcon, Stat } from '../components/ui';
import { longDate } from '../lib/dates';

// Who uses the platform (spec 31): different people who were signed in and
// used it. Counts only; a parent counts by their child.

const monthName = (m: string) => new Date(`${m}-01T00:00:00Z`).toLocaleDateString('en-GB', { month: 'long', year: 'numeric', timeZone: 'UTC' });

export function ActivityPage() {
  const report = useActivityReport();
  const d = report.data;
  const most = Math.max(1, ...(d?.days ?? []).map((x) => x.total));
  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>
            <PageIcon icon={Activity} />
            Who uses the platform
          </h1>
          <p className="muted">Different people who signed in and used it, the whole school. Counted since this report was switched on; nothing earlier is known.</p>
        </div>
      </div>
      {report.isPending ? (
        <Loading />
      ) : report.isError || !d ? (
        <ErrorNotice error={report.error} title="Couldn’t load the report" />
      ) : (
        <>
          <div className="stats">
            <Stat value={d.today} label="Today" />
            <Stat value={d.last_15} label="Last 15 days" />
            <Stat value={d.last_30} label="Last 30 days" />
            <Stat value={d.previous_count} label={monthName(d.previous_month)} />
          </div>
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>Day</th>
                  <th className="num">Students</th>
                  <th className="num">Teachers</th>
                  <th className="num" title="Families: a parent counts by their child">
                    Parents
                  </th>
                  <th className="num">Everyone</th>
                  <th style={{ width: '34%' }} aria-hidden />
                </tr>
              </thead>
              <tbody>
                {d.days.map((day) => (
                  <tr key={day.date}>
                    <td className="nowrap">{longDate(day.date)}</td>
                    <td className="num">{day.students}</td>
                    <td className="num">{day.teachers}</td>
                    <td className="num">{day.parents}</td>
                    <td className="num">
                      <strong>{day.total}</strong>
                    </td>
                    <td aria-hidden>
                      <span className="bar">
                        <span style={{ width: `${(100 * day.total) / most}%` }} />
                      </span>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </>
      )}
    </div>
  );
}
