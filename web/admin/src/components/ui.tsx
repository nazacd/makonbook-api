import { X, type LucideIcon } from 'lucide-react';
import { useId, useLayoutEffect, useRef, type ReactNode } from 'react';
import { useSearchParams } from 'react-router';

import { describe } from '../api/client';
import { useMe, type MarkState, type WriteStatus } from '../api/hooks';
import { msg, t } from '../i18n';

export function Notice({ tone = 'info', title, children }: { tone?: 'info' | 'success' | 'warning' | 'error'; title?: string; children?: ReactNode }) {
  return (
    <div className={`notice ${tone}`} role={tone === 'error' ? 'alert' : 'status'}>
      {title && <b>{title}</b>}
      {children}
    </div>
  );
}

export function ErrorNotice({ error, title }: { error: unknown; title?: string }) {
  return (
    <Notice tone="error" title={title ?? t('Couldn’t load this')}>
      {describe(error)}
    </Notice>
  );
}

export function Loading({ label }: { label?: string }) {
  return (
    <div className="empty" aria-live="polite">
      <span className="spinner" aria-hidden /> <span className="muted">{label ?? t('Loading…')}</span>
    </div>
  );
}

export function Empty({ children }: { children: ReactNode }) {
  return <div className="empty">{children}</div>;
}

const MARK: Record<MarkState, { label: string; tone: string }> = {
  present: { label: msg('Present'), tone: 'success' },
  late: { label: msg('Late'), tone: 'warning' },
  absent: { label: msg('Absent'), tone: 'danger' },
  pending: { label: msg('Not scanned yet'), tone: '' },
};

export function MarkChip({ state }: { state: string }) {
  const m = MARK[state as MarkState] ?? { label: state, tone: '' };
  return <span className={`chip ${m.tone}`}>{t(m.label)}</span>;
}

export const WRITE_STATUS: Record<WriteStatus, { label: string; tone: string; help: string }> = {
  pending: { label: msg('Waiting|write'), tone: 'accent', help: msg('Queued; the worker sends it within a minute.') },
  sent: { label: msg('Sent'), tone: 'success', help: msg('HolliHop has it.') },
  unchanged: { label: msg('Already there'), tone: 'success', help: msg('HolliHop already had this mark.') },
  set_manually: { label: msg('Set by hand'), tone: 'warning', help: msg('Someone had set this day by hand in HolliHop, so theirs stands. Check it there.') },
  dry_run: { label: msg('Dry run'), tone: '', help: msg('Writing to HolliHop is switched off; nothing was sent.') },
  superseded: { label: msg('Replaced'), tone: '', help: msg('A later correction of this mark replaced it.') },
  failed: { label: msg('Failed'), tone: 'danger', help: msg('HolliHop kept refusing it. Retry, or set it in HolliHop.') },
};

export function WriteChip({ status }: { status: WriteStatus }) {
  const w = WRITE_STATUS[status];
  return (
    <span className={`chip ${w.tone}`} title={t(w.help)}>
      {t(w.label)}
    </span>
  );
}

/** The branch filter, kept in the URL (?office=3). */
export function useOfficeParam(): [number | undefined, (id: number | undefined) => void] {
  const [params, setParams] = useSearchParams();
  const raw = params.get('office');
  const id = raw && /^\d+$/.test(raw) ? Number(raw) : undefined;
  const set = (next: number | undefined) =>
    setParams(
      (p) => {
        if (next === undefined) p.delete('office');
        else p.set('office', String(next));
        return p;
      },
      { replace: true },
    );
  return [id, set];
}

/** Picks one of the admin's branches, or all of them. Hidden with only one. */
export function OfficeSelect({ value, onChange }: { value: number | undefined; onChange: (id: number | undefined) => void }) {
  const me = useMe().data;
  if (!me || me.offices.length < 2) return null;
  return (
    <label>
      <span className="visually-hidden">{t('Branch')}</span>
      <select
        className="select"
        value={value ?? ''}
        onChange={(e) => onChange(e.target.value === '' ? undefined : Number(e.target.value))}>
        <option value="">{me.all_branches ? t('All branches') : t('All my branches')}</option>
        {me.offices.map((o) => (
          <option key={o.id} value={o.id}>
            {o.name}
          </option>
        ))}
      </select>
    </label>
  );
}

export function Stat({ value, label }: { value: number; label: string }) {
  return (
    <div className="stat">
      <b>{value}</b>
      <span>{label}</span>
    </div>
  );
}

/** A page title's icon tile (the web's page headers). */
export function PageIcon({ icon: I }: { icon: LucideIcon }) {
  return (
    <span className="page-icon" aria-hidden>
      <I size={19} strokeWidth={2} />
    </span>
  );
}

/**
 * A panel at the side over the dimmed page, for an editor (a full-screen
 * sheet on a phone): a modal <dialog>, so the page behind can't be reached.
 * Escape, a click on the dimmed page and the cross all ask onClose, which may
 * decline (unsaved changes); the parent unmounts the drawer to close it.
 */
export function Drawer({ title, onClose, children, footer }: { title: ReactNode; onClose: () => void; children: ReactNode; footer?: ReactNode }) {
  const ref = useRef<HTMLDialogElement>(null);
  const pressedOutside = useRef(false);
  const id = useId();
  // Opened once drawn (then the field marked data-autofocus takes the
  // focus); closed before it leaves the page, so the browser gives the focus
  // back to what opened it.
  useLayoutEffect(() => {
    const d = ref.current;
    if (d && !d.open) {
      d.showModal();
      d.querySelector<HTMLElement>('[data-autofocus]')?.focus();
    }
    return () => d?.close();
  }, []);
  return (
    <dialog
      ref={ref}
      className="drawer"
      aria-labelledby={id}
      onKeyDown={(e) => {
        if (e.key !== 'Escape') return;
        e.preventDefault(); // the dialog would close itself
        onClose();
      }}
      onCancel={(e) => {
        e.preventDefault();
        onClose();
      }}
      onMouseDown={(e) => (pressedOutside.current = e.target === e.currentTarget)}
      onClick={(e) => {
        if (pressedOutside.current && e.target === e.currentTarget) onClose();
        pressedOutside.current = false;
      }}>
      <div className="drawer-head">
        <h2 id={id}>{title}</h2>
        <button type="button" className="icon-btn" onClick={onClose} aria-label={t('Close')} title={t('Close')}>
          <X size={17} aria-hidden />
        </button>
      </div>
      <div className="drawer-body">{children}</div>
      {footer && <div className="drawer-foot">{footer}</div>}
    </dialog>
  );
}
