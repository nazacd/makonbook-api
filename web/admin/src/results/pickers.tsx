import { useEffect, useState } from 'react';

import { readingHolliHop, useSatFindStudents, useSatFindTeachers, type SatCandidate, type SatSubject } from '../api/hooks';
import { Empty, ErrorNotice } from '../components/ui';
import { t } from '../i18n';
import { SUBJECT, Waiting } from './common';

/** A HolliHop subject in the panel's language, or as HolliHop wrote it. */
function subjectName(s: string): string {
  const known = SUBJECT[s as SatSubject] as string | undefined;
  return known ? t(known) : s;
}

function useDebounced(value: string, ms = 250) {
  const [v, setV] = useState(value);
  useEffect(() => {
    const t = setTimeout(() => setV(value.trim()), ms);
    return () => clearTimeout(t);
  }, [value, ms]);
  return v;
}

/** Finds a HolliHop teacher by name; `onPick` gets the one chosen. */
export function TeacherPicker({ onPick, busy, label = t('Find a teacher') }: { onPick: (id: number, name: string) => void; busy?: boolean; label?: string }) {
  const [q, setQ] = useState('');
  const term = useDebounced(q);
  const found = useSatFindTeachers(term);
  const rows = found.data?.teachers ?? [];
  return (
    <div className="stack" style={{ gap: 8 }}>
      <input className="input" type="search" autoFocus placeholder={label} aria-label={label} value={q} onChange={(e) => setQ(e.target.value)} />
      {found.isError && <ErrorNotice error={found.error} />}
      {readingHolliHop(found.failureReason) && <Waiting reason={found.failureReason} />}
      {term.length >= 2 && found.isSuccess && rows.length === 0 && <Empty>{t('Nobody by that name in HolliHop.')}</Empty>}
      {rows.length > 0 && (
        <div className="results">
          {rows.map((x) => (
            <button key={x.id} type="button" className="result" disabled={busy} onClick={() => onPick(x.id, x.name)}>
              <span>
                <b>{x.name}</b>
                {x.subject && <span className="small muted"> {subjectName(x.subject)}</span>}
              </span>
              {!x.employed && <span className="chip plain">{t('Left|teacher')}</span>}
            </button>
          ))}
        </div>
      )}
    </div>
  );
}

/** A student HolliHop has, with whether they studied before the sitting and who taught them. */
export function CandidateRow({ c, onPick, busy, current }: { c: SatCandidate; onPick: () => void; busy?: boolean; current?: boolean }) {
  return (
    <div className={`sat-candidate${current ? ' current' : ''}`}>
      <div>
        <b>{c.name}</b> <span className="small faint tabular">{t('{n}% alike', { n: Math.round(c.score * 100) })}</span>
        <div className="small muted">
          {c.studied ? t('Studied here before the test') : t('Not in a group before the test')}
          {c.credits.length > 0 && `: ${c.credits.map((x) => t('{subject} with {teacher}', { subject: t(SUBJECT[x.subject]), teacher: x.teacher_name })).join(', ')}`}
        </div>
      </div>
      {current ? (
        <span className="chip success">{t('Chosen')}</span>
      ) : (
        <button type="button" className="btn secondary small" disabled={busy} onClick={onPick}>
          {t('Choose|action')}
        </button>
      )}
    </div>
  );
}

/** Finds another HolliHop student by name. */
export function StudentPicker({ date, onPick, busy, current }: { date: string; onPick: (id: number) => void; busy?: boolean; current: number | null }) {
  const [q, setQ] = useState('');
  const term = useDebounced(q);
  const found = useSatFindStudents(term, date);
  const rows = found.data?.students ?? [];
  return (
    <div className="stack" style={{ gap: 8 }}>
      <input className="input" type="search" placeholder={t('Find another student in HolliHop')} aria-label={t('Find a student')} value={q} onChange={(e) => setQ(e.target.value)} />
      {found.isError && <ErrorNotice error={found.error} />}
      {readingHolliHop(found.failureReason) && <Waiting reason={found.failureReason} />}
      {term.length >= 2 && found.isSuccess && rows.length === 0 && <Empty>{t('Nobody by that name in HolliHop.')}</Empty>}
      {rows.map((c) => (
        <CandidateRow key={c.id} c={c} busy={busy} current={c.id === current} onPick={() => onPick(c.id)} />
      ))}
    </div>
  );
}
