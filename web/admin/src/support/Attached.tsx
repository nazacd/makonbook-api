import { useState } from 'react';

import { useAttach, useAttachCandidates, useAttached } from '../api/hooks';
import { Empty, ErrorNotice, Loading } from '../components/ui';
import { t } from '../i18n';
import { dateTime } from '../lib/dates';

// The teachers a support teacher serves (spec 43.2): each teacher has one
// support teacher, a support teacher several, never two whose lessons start
// within 15 minutes of each other on a weekday (the API refuses, saying
// which lessons). The support teacher checks their groups' homework at the
// start of each lesson, in the phone app.

export function AttachedTeachers({ id, name }: { id: number; name: string }) {
  const list = useAttached(id);
  const attach = useAttach(id);
  const [q, setQ] = useState('');
  const [pick, setPick] = useState(0);
  const candidates = useAttachCandidates(q.trim());
  const teachers = list.data?.teachers ?? [];
  const options = (candidates.data?.teachers ?? []).filter((c) => !teachers.some((a) => a.teacher.id === c.teacher.id));
  return (
    <div className="panel">
      <h2>
        {t('Teachers they serve')} <span className="muted tabular">{teachers.length}</span>
      </h2>
      <p className="small muted" style={{ marginTop: 0 }}>
        {t('In the first minutes of each lesson of these teachers’ groups, {name} checks every student’s homework in the phone app. A teacher has one support teacher; two teachers whose lessons start less than 15 minutes apart can’t share one.', { name })}
      </p>
      {list.isPending ? (
        <Loading />
      ) : list.isError ? (
        <ErrorNotice error={list.error} />
      ) : teachers.length === 0 ? (
        <Empty>{t('No teachers yet.')}</Empty>
      ) : (
        <div className="table-wrap">
          <table>
            <thead>
              <tr>
                <th>{t('Teacher')}</th>
                <th>{t('Attached by')}</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {teachers.map((a) => (
                <tr key={a.teacher.id}>
                  <td>
                    {a.teacher.name}
                    {!a.employed && <span className="chip warning" style={{ marginLeft: 8 }}>{t('Gone from HolliHop')}</span>}
                  </td>
                  <td className="small">
                    {a.attached_by}, {dateTime(a.attached_at)}
                  </td>
                  <td className="nowrap">
                    <button
                      className="btn link small"
                      disabled={attach.isPending}
                      onClick={() => window.confirm(t('Detach {teacher} from {name}?', { teacher: a.teacher.name, name })) && attach.mutate({ teacher: a.teacher.id, detach: true })}>
                      {t('Detach')}
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      <div className="toolbar" style={{ marginTop: 12 }}>
        <input className="input" value={q} onChange={(e) => setQ(e.target.value)} placeholder={t('Find a teacher')} aria-label={t('Find a teacher')} style={{ width: 220 }} />
        <select className="select" value={pick} onChange={(e) => setPick(Number(e.target.value))} aria-label={t('Teacher')} style={{ minWidth: 220 }}>
          <option value={0}>{t('Choose a teacher')}</option>
          {options.map((c) => (
            <option key={c.teacher.id} value={c.teacher.id} disabled={c.support_teacher_id !== null}>
              {c.support_teacher_id !== null ? t('{name} (has a support teacher)', { name: c.teacher.name }) : c.teacher.name}
            </option>
          ))}
        </select>
        <button className="btn small" disabled={pick === 0 || attach.isPending} onClick={() => attach.mutate({ teacher: pick }, { onSuccess: () => setPick(0) })}>
          {attach.isPending ? t('Saving…') : t('Attach')}
        </button>
      </div>
      {attach.isError && <ErrorNotice error={attach.error} title={t('Not changed')} />}
    </div>
  );
}
