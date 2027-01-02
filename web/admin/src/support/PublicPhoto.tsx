import { useRef, useState } from 'react';

import { useSupportPortrait, type SupportTeacherDetail } from '../api/hooks';
import { photoProblem, portraitJpeg } from '../lib/portrait';
import { PersonPhoto } from '../staff/Photo';
import { t } from '../i18n';

// A support teacher's public photo (spec 37.10): the school's picture of
// them, like the teachers'. Parents see only this one; students see it while
// the person has chosen no photo of their own.

export function PublicPhoto({ data }: { data: SupportTeacherDetail }) {
  const { id, name } = data.profile;
  const photo = useSupportPortrait(id);
  const input = useRef<HTMLInputElement>(null);
  const [problem, setProblem] = useState('');
  const has = !!data.portrait_url;
  const save = async (file: File | null | undefined) => {
    if (file === undefined) return;
    setProblem('');
    try {
      await photo.save(file && (await portraitJpeg(file)));
    } catch (e) {
      setProblem(photoProblem(e));
    }
  };
  return (
    <div className="panel">
      <h2>{t('Public photo')}</h2>
      <section className="emp-photo-edit" aria-label={t('Public photo')}>
        <PersonPhoto url={data.portrait_url} name={name} alt={has ? t('{name}’s photo', { name }) : ''} className="large" />
        <div className="emp-photo-side">
          <p className="small muted" style={{ margin: 0 }}>
            {t('Parents see this photo. Students see it too, until the teacher chooses a photo of their own in the app.')}
          </p>
          <span className="toolbar">
            <button type="button" className="btn secondary small" disabled={photo.isPending} onClick={() => input.current?.click()}>
              {photo.isPending ? t('Uploading…') : has ? t('Replace') : t('Upload')}
            </button>
            {has && (
              <button type="button" className="btn danger small" disabled={photo.isPending} onClick={() => window.confirm(t('Remove {name}’s photo?', { name })) && void save(null)}>
                {t('Remove')}
              </button>
            )}
          </span>
          <span className="small faint">{t('Cropped to 3 by 4, like the portraits.')}</span>
          <input
            ref={input}
            type="file"
            accept="image/jpeg,image/png,image/webp"
            hidden
            onChange={(e) => {
              void save(e.target.files?.[0]);
              e.target.value = '';
            }}
          />
          {problem && (
            <span className="small field-error" role="alert">
              {problem}
            </span>
          )}
        </div>
      </section>
    </div>
  );
}
