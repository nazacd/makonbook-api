import { BellRing } from 'lucide-react';
import { Link } from 'react-router';

import { useHomeworkAlerts } from '../api/hooks';
import { Empty, ErrorNotice, Loading, OfficeSelect, PageIcon, useOfficeParam } from '../components/ui';
import { msg, t } from '../i18n';
import { clock } from '../lib/dates';
import { alertStatus, channelName, useDayParam } from './ChecksPage';

// The parent alerts' log (spec 43.4): for each student marked not done in a
// finished check, and each absent from a lesson that ended, an SMS to each parent's number, a message from the
// parents' bot to each linked chat, and the app's notice. A number shows
// its last digits only.

const TONE: Record<string, string> = { pending: 'accent', sending: 'accent', sent: 'success', failed: 'danger', skipped: 'plain', unknown: 'warning' };

const KIND: Record<string, string> = { homework: msg('Homework not done'), absence: msg('Absent|alert') };
const kindName = (k: string) => (KIND[k] ? t(KIND[k]) : k);

export function SupportAlertsPage() {
  const [day, setDay] = useDayParam();
  const [officeId, setOfficeId] = useOfficeParam();
  const q = useHomeworkAlerts(day, officeId);
  const alerts = q.data?.alerts ?? [];
  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>
            <PageIcon icon={BellRing} />
            {t('Parent alerts')}
          </h1>
          <p className="muted">{t('What parents were sent, by SMS, by the parents’ Telegram bot and in the app: when homework was marked not done, and 10 minutes after a lesson their child was absent from. Messages go between 08:00 and 22:00, within a day. A refused one is tried again until then; one that may have arrived is never sent again.')}</p>
        </div>
      </div>
      <div className="toolbar">
        <input className="input" type="date" value={day} onChange={(e) => e.target.value && setDay(e.target.value)} aria-label={t('Day')} style={{ width: 160 }} />
        <OfficeSelect value={officeId} onChange={setOfficeId} />
      </div>
      {q.isPending ? (
        <Loading />
      ) : q.isError ? (
        <ErrorNotice error={q.error} />
      ) : alerts.length === 0 ? (
        <Empty>{t('No alerts this day.')}</Empty>
      ) : (
        <div className="panel">
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>{t('Student')}</th>
                  <th>{t('Group')}</th>
                  <th>{t('About|alert')}</th>
                  <th>{t('Channel')}</th>
                  <th>{t('To|recipient')}</th>
                  <th>{t('Status')}</th>
                  <th>{t('Why')}</th>
                </tr>
              </thead>
              <tbody>
                {alerts.map((a) => (
                  <tr key={a.id}>
                    <td>{a.student.name}</td>
                    <td className="small">
                      <Link to={a.session_id ? `/sessions/${a.session_id}` : `/support/checks/${a.check_id}`}>{a.group.name}</Link>
                    </td>
                    <td className="small">{kindName(a.kind)}</td>
                    <td className="small">{channelName(a.channel)}</td>
                    {/* i18n-ignore: a masked number or a channel's target */}
                    <td className="small tabular nowrap">{a.channel === 'telegram' ? t('A linked chat') : a.channel === 'app' ? t('Phones with the code') : a.target}</td>
                    <td className="small nowrap">
                      <span className={`chip ${TONE[a.status] ?? 'plain'}`}>{alertStatus(a.status)}</span>
                      {a.sent_at && <span className="faint"> {clock(a.sent_at)}</span>}
                      {a.tries > 1 && <span className="faint"> {t('({n} tries)', { n: a.tries })}</span>}
                    </td>
                    <td className="small">{a.error || <span className="faint">{t('None')}</span>}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      )}
    </div>
  );
}
