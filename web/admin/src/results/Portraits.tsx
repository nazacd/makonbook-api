import { useMemo, useRef, useState } from 'react';

import { useSatPortraits, useSatRemovePortrait, useSatSetPortrait, type SatPortrait } from '../api/hooks';
import { Empty, ErrorNotice, Loading } from '../components/ui';
import { photoProblem, portraitJpeg } from '../lib/portrait';
import { msg, t, tn } from '../i18n';
import placeholder from './art/placeholder.jpg';

// The teachers' portraits (spec 37.10): the school's own pictures, the same
// dark studio for everyone, shown on the statistics and served to the app.
// A picture chosen here is cropped to 3 by 4 and sent as a JPEG of at most
// 960 by 1280 (lib/portrait.ts, which the Employees page shares).

type Show = 'missing' | 'credited' | 'support' | 'all';
const SHOW: Record<Show, string> = { missing: msg('Without a portrait'), credited: msg('With results'), support: msg('Support teachers'), all: msg('Everyone') };

export function Portraits() {
  const q = useSatPortraits();
  const [show, setShow] = useState<Show>('missing');
  const [find, setFind] = useState('');
  const list = useMemo(() => {
    const all = q.data?.teachers ?? [];
    const words = find.trim().toLowerCase();
    return all
      .filter((t) => (show === 'missing' ? !t.portrait_url : show === 'credited' ? t.credited : show === 'support' ? t.support : true))
      .filter((t) => !words || t.name.toLowerCase().includes(words))
      .sort((a, b) => Number(b.credited) - Number(a.credited) || a.name.localeCompare(b.name));
  }, [q.data, show, find]);
  const all = q.data?.teachers ?? [];
  const done = all.filter((t) => t.portrait_url).length;
  const boardMissing = all.filter((t) => t.credited && !t.portrait_url).length;
  return (
    <section className="card stack" style={{ gap: 12 }} aria-labelledby="sat-portraits">
      <div>
        <h2 id="sat-portraits">{t('Teacher portraits')}</h2>
        <p className="small muted">
          {t('The school’s own picture of each teacher, shown on the statistics and later in the app. A picture is cropped to 3 by 4 like the others; a teacher without one shows a silhouette.')}
          {q.data &&
            ` ${
              boardMissing
                ? tn(all.length, '{done} of {n} teacher has one; {missing} with results still don’t.', '{done} of {n} teachers have one; {missing} with results still don’t.', {
                    done,
                    missing: boardMissing,
                  })
                : tn(all.length, '{done} of {n} teacher has one.', '{done} of {n} teachers have one.', { done })
            }`}
        </p>
      </div>
      <div className="toolbar">
        <div className="seg" role="group" aria-label={t('Show')}>
          {(['missing', 'credited', 'support', 'all'] as const).map((s) => (
            <button key={s} type="button" className={show === s ? 'on' : ''} aria-pressed={show === s} onClick={() => setShow(s)}>
              {t(SHOW[s])}
            </button>
          ))}
        </div>
        <input className="input" type="search" placeholder={t('Find a teacher')} aria-label={t('Find a teacher')} value={find} onChange={(e) => setFind(e.target.value)} />
      </div>
      {q.isPending ? (
        <Loading />
      ) : q.isError ? (
        <ErrorNotice error={q.error} />
      ) : list.length === 0 ? (
        <Empty>{show === 'missing' && !find ? t('Every teacher has a portrait.') : t('No teacher here.')}</Empty>
      ) : (
        <ul className="sat-portraits">
          {list.map((x) => (
            <PortraitCard key={x.id} t={x} />
          ))}
        </ul>
      )}
    </section>
  );
}

function PortraitCard({ t: x }: { t: SatPortrait }) {
  const set = useSatSetPortrait();
  const remove = useSatRemovePortrait();
  const input = useRef<HTMLInputElement>(null);
  const [problem, setProblem] = useState('');
  const busy = set.isPending || remove.isPending;
  const choose = async (file: File | undefined) => {
    if (!file) return;
    setProblem('');
    try {
      const image = await portraitJpeg(file);
      await set.mutateAsync({ id: x.id, image });
    } catch (e) {
      setProblem(photoProblem(e));
    }
  };
  return (
    <li className="sat-portrait-card">
      <img className={`sat-portrait${x.portrait_url ? '' : ' none'}`} src={x.portrait_url ?? placeholder} alt={x.portrait_url ? t('{name}’s portrait', { name: x.name }) : ''} loading="lazy" />
      <b>{x.name}</b>
      <span className="small muted">
        {x.support ? t('Support teacher') : x.credited ? t('Has results') : t('No results yet')}
        {!x.employed && `, ${t('left|teacher')}`}
      </span>
      <span className="sat-portrait-actions">
        <button type="button" className="btn secondary small" disabled={busy} onClick={() => input.current?.click()}>
          {set.isPending ? t('Uploading…') : x.portrait_url ? t('Replace') : t('Upload')}
        </button>
        {x.portrait_url && (
          <button
            type="button"
            className="btn danger small"
            disabled={busy}
            onClick={() => {
              if (window.confirm(t('Remove {name}’s portrait?', { name: x.name }))) remove.mutate(x.id, { onError: (e) => setProblem(photoProblem(e)) });
            }}>
            {t('Remove')}
          </button>
        )}
      </span>
      <input
        ref={input}
        type="file"
        accept="image/jpeg,image/png,image/webp"
        hidden
        onChange={(e) => {
          void choose(e.target.files?.[0]);
          e.target.value = '';
        }}
      />
      {problem && (
        <span className="small sat-portrait-problem" role="alert">
          {problem}
        </span>
      )}
    </li>
  );
}
