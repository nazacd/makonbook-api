import { NotebookPen } from 'lucide-react';
import { useState } from 'react';

import { describe } from '../api/client';
import { useHomeworkGroups, useHomeworkReminders, useHomeworkSettings, useMe, useSaveHomeworkSettings, type HomeworkOfficeGroup } from '../api/hooks';
import { Empty, ErrorNotice, Loading, Notice, OfficeSelect, PageIcon, useOfficeParam } from '../components/ui';
import { msg, t, tn } from '../i18n';
import { dayMonth, longDate } from '../lib/dates';

// The office's list of homework (spec 44.10): the groups that had a lesson
// with no homework in the last two weeks, by branch and name, and the
// reminder to teachers. A plain list: nobody is counted or ranked.

type Kind = HomeworkOfficeGroup['lessons'][number]['homework'];

const KIND: Record<Kind, { label: string; tone: string; help: string }> = {
  given: { label: msg('Given|homework'), tone: 'success', help: msg('Homework was given, or one was still to hand in') },
  course: { label: msg('Course|homework'), tone: 'success', help: msg('The course’s own homework of the lesson') },
  paper: { label: msg('Paper|homework'), tone: 'success', help: msg('The teacher said it was given on paper') },
  skipped: { label: msg('None this time|homework'), tone: 'plain', help: msg('The teacher said there is none this time') },
  waiting: { label: msg('Today|homework'), tone: 'plain', help: msg('The lesson was today: there is still time') },
  none: { label: msg('No homework'), tone: 'warning', help: msg('Nothing was given that we know of') },
};

export function HomeworkGroupsPage() {
  const [office, setOffice] = useOfficeParam();
  const [all, setAll] = useState(false);
  const groups = useHomeworkGroups(office, all);
  const reminders = useHomeworkReminders();
  const settings = useHomeworkSettings();
  const list = groups.data?.groups ?? [];
  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>
            <PageIcon icon={NotebookPen} />
            {t('Groups without homework')}
          </h1>
          <p className="muted">
            {t('Groups with a lesson in the last two weeks after which no homework was given. A teacher may have given it another way: ask first. One-to-one lessons and trial groups aren’t here.')}
          </p>
        </div>
      </div>
      <Reminders />
      <div className="toolbar">
        <OfficeSelect value={office} onChange={setOffice} />
        <label className="toolbar" style={{ gap: 6 }}>
          <input type="checkbox" checked={all} onChange={(e) => setAll(e.target.checked)} />
          {t('Show every group')}
        </label>
      </div>
      {reminders.isError && (
        <Notice tone="error" title={t('Couldn’t save')}>
          {describe(reminders.error)}
        </Notice>
      )}
      {groups.isPending ? (
        <Loading />
      ) : groups.isError ? (
        <ErrorNotice error={groups.error} />
      ) : list.length === 0 ? (
        <Empty>{all ? t('No group had a lesson in the last two weeks.') : t('Every group had homework after each lesson.')}</Empty>
      ) : (
        <div className="panel">
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>{t('Group')}</th>
                  <th>{t('Branch')}</th>
                  <th>{t('Teachers')}</th>
                  <th>{t('Lessons and their homework')}</th>
                  <th>{t('Reminder')}</th>
                </tr>
              </thead>
              <tbody>
                {list.map((g) => (
                  <tr key={g.id}>
                    <td>{g.name}</td>
                    <td className="small">{g.office_name}</td>
                    <td className="small">{g.teachers.join(', ')}</td>
                    <td>
                      <div className="toolbar" style={{ gap: 6 }}>
                        {g.lessons.map((l) => (
                          <span key={l.day} className={`chip ${KIND[l.homework].tone}`} title={`${longDate(l.day)}: ${t(KIND[l.homework].help)}`}>
                            {dayMonth(l.day)}, {t(KIND[l.homework].label)}
                          </span>
                        ))}
                      </div>
                    </td>
                    <td>
                      <button
                        type="button"
                        role="switch"
                        aria-checked={g.reminders}
                        aria-label={t('Remind the teachers of {group}', { group: g.name })}
                        title={settings.data && !settings.data.reminders_on ? t('The reminders are off for every group now') : undefined}
                        className={g.reminders ? 'switch on' : 'switch'}
                        disabled={reminders.isPending}
                        onClick={() => reminders.mutate({ group: g.id, on: !g.reminders })}>
                        <span />
                      </button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          {!all && <p className="small muted" style={{ padding: '0 16px 12px' }}>{tn(list.length, '{n} group', '{n} groups')}</p>}
        </div>
      )}
    </div>
  );
}

/** The reminder for every branch: who sees them all switches it. */
function Reminders() {
  const me = useMe().data;
  const settings = useHomeworkSettings();
  const save = useSaveHomeworkSettings();
  if (!settings.data) return settings.isError ? <ErrorNotice error={settings.error} /> : null;
  const on = settings.data.reminders_on;
  return (
    <section className="card stack" style={{ gap: 10 }}>
      <div className="setting">
        <span>
          <strong>{t('Remind teachers to give homework')}</strong>
          <span className="small muted" style={{ display: 'block' }}>
            {t('A kind message in the app one hour after a lesson with no homework (at the latest at 21:00), and once more the next day at 12:00. The teacher can answer “Given on paper” or “No homework this time” with one tap, or switch these messages off for themselves.')}
          </span>
        </span>
        <button
          type="button"
          role="switch"
          aria-checked={on}
          aria-label={t('Remind teachers to give homework')}
          className={on ? 'switch on' : 'switch'}
          disabled={!me?.all_branches || save.isPending}
          onClick={() => save.mutate({ reminders_on: !on })}>
          <span />
        </button>
      </div>
      {!on && <Notice>{t('Off for every group now. Switch it on once teachers have the new version of the app.')}</Notice>}
      {save.isError && (
        <Notice tone="error" title={t('Couldn’t save')}>
          {describe(save.error)}
        </Notice>
      )}
    </section>
  );
}
