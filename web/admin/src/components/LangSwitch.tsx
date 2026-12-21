import { LANGS, setLang, t, useLang } from '../i18n';

/** EN, RU, UZ: the panel's language, kept in this browser. */
export function LangSwitch({ className = '' }: { className?: string }) {
  const current = useLang();
  return (
    <div className={`seg lang-switch ${className}`} role="group" aria-label={t('Language')}>
      {LANGS.map((l) => (
        <button
          key={l.id}
          type="button"
          lang={l.id}
          className={l.id === current ? 'on' : undefined}
          aria-pressed={l.id === current}
          aria-label={l.name}
          title={l.name}
          onClick={() => setLang(l.id)}>
          {l.short}
        </button>
      ))}
    </div>
  );
}
