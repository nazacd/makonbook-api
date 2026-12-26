import { IdCard } from 'lucide-react';
import { useDeferredValue, useMemo, useRef, useState } from 'react';

import { ApiError, describe } from '../api/client';
import {
  useDeleteEmployee,
  useEmployeePeople,
  useEmployees,
  useRemoveEmployeePhoto,
  useRemoveTeacherTelegram,
  useSaveEmployee,
  useSetEmployeePhoto,
  type Employee,
  type EmployeeInput,
  type EmployeeLink,
  type EmployeePerson,
} from '../api/hooks';
import { Drawer, Empty, ErrorNotice, Loading, PageIcon } from '../components/ui';
import { andList, msg, t, tn } from '../i18n';
import { dateTime, formatDay, schoolDayOf } from '../lib/dates';
import { branch, properName } from '../lib/names';
import { photoProblem, portraitJpeg } from '../lib/portrait';
import { groupOf, isIntern, phoneText, positionOf, positionText } from './people';
import { PersonPhoto } from './Photo';

// The school's employees (spec 44), for the CEO, the IT moderator and
// managers (the staff right): everyone who works at SAT MAKON, from the
// office's staff list and the panel, as cards with their photo. Each is
// joined to whom HolliHop or the panel knows (a teacher, a HolliHop
// employee, a panel account), so that person finds their photo and details
// on their Profile; a teacher's photo is their portrait on the results board
// and in the app. A card opens the editor, a drawer at the side.

type GroupFilter = 'all' | 'teachers' | 'support' | 'office' | 'interns';
const GROUPS: { id: GroupFilter; label: string }[] = [
  { id: 'all', label: msg('Everyone') },
  { id: 'teachers', label: msg('Teachers') },
  { id: 'support', label: msg('Support') },
  { id: 'office', label: msg('Office') },
  { id: 'interns', label: msg('Interns') },
];

type OfficeFilter = 'all' | 'none' | number;

const inGroup = (e: Employee, g: GroupFilter) => (g === 'all' ? true : g === 'interns' ? isIntern(e) : groupOf(e) === g);
const digits = (s: string) => s.replace(/\D/g, '');

/** Whether the employee has every word of the search in their name, phone or position. */
function matches(e: Employee, find: string): boolean {
  const words = find.toLowerCase().split(/\s+/).filter(Boolean);
  if (words.length === 0) return true;
  const pos = positionOf(e);
  const text = [e.name, pos, positionText(pos), e.phone, phoneText(e.phone)].join(' ').toLowerCase();
  const phone = digits(e.phone);
  // A number typed any way ("90-123", "(90)123") is matched by its digits.
  return words.every((w) => text.includes(w) || (/^[\d+()-]+$/.test(w) && digits(w).length >= 3 && phone.includes(digits(w))));
}

export function EmployeesPage() {
  const q = useEmployees();
  const [find, setFind] = useState('');
  const [office, setOffice] = useState<OfficeFilter>('all');
  const [group, setGroup] = useState<GroupFilter>('all');
  const [showLeft, setShowLeft] = useState(false);
  const [editing, setEditing] = useState<number | 'new' | null>(null);

  const all = useMemo(() => q.data?.employees ?? [], [q.data]);
  const offices = q.data?.offices ?? [];
  const working = all.filter((e) => !e.left_at);
  const leftCount = all.length - working.length;
  // Every filter but the group, whose buttons count what each would show.
  const base = useMemo(
    () =>
      all.filter(
        (e) =>
          (showLeft || !e.left_at) &&
          (office === 'all' ? true : office === 'none' ? e.office_id === null : e.office_id === office) &&
          matches(e, find),
      ),
    [all, showLeft, office, find],
  );
  const list = base.filter((e) => inGroup(e, group));
  const current = typeof editing === 'number' ? all.find((e) => e.id === editing) : undefined;

  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>
            <PageIcon icon={IdCard} />
            {t('Employees')}
          </h1>
          {q.data && (
            <p className="muted">
              {[
                tn(working.length, '{n} working', '{n} working'),
                tn(working.filter((e) => e.photo_url).length, '{n} with a photo', '{n} with a photo'),
                tn(working.filter((e) => (e.teacher && !e.teacher.office) || e.hollihop_employee).length, '{n} joined to HolliHop', '{n} joined to HolliHop'),
              ].join(', ')}
            </p>
          )}
        </div>
        <button className="btn" onClick={() => setEditing('new')}>
          {t('Add an employee')}
        </button>
      </div>

      <div className="toolbar emp-filters">
        <input
          className="input emp-find-input"
          type="search"
          placeholder={t('Name, phone or position')}
          aria-label={t('Find an employee')}
          value={find}
          onChange={(e) => setFind(e.target.value)}
        />
        <label>
          <span className="visually-hidden">{t('Branch')}</span>
          <select
            className="select"
            value={String(office)}
            onChange={(e) => setOffice(e.target.value === 'all' || e.target.value === 'none' ? e.target.value : Number(e.target.value))}>
            <option value="all">{t('All branches')}</option>
            {offices.map((o) => (
              <option key={o.id} value={o.id}>
                {branch(o.name)}
              </option>
            ))}
            <option value="none">{t('No branch')}</option>
          </select>
        </label>
        <div className="seg seg-scroll" role="group" aria-label={t('Who')}>
          {GROUPS.map((g) => (
            <button key={g.id} type="button" className={group === g.id ? 'on' : undefined} aria-pressed={group === g.id} onClick={() => setGroup(g.id)}>
              {t(g.label)}
              {q.data && <span className="count">{base.filter((e) => inGroup(e, g.id)).length}</span>}
            </button>
          ))}
        </div>
        <label className="check">
          <input type="checkbox" checked={showLeft} onChange={(e) => setShowLeft(e.target.checked)} />
          {t('Those who left')}
          {q.data && <span className="faint tabular">{leftCount}</span>}
        </label>
      </div>

      {q.isPending ? (
        <Loading />
      ) : q.isError ? (
        <ErrorNotice error={q.error} />
      ) : all.length === 0 ? (
        <Empty>{t('Nobody is on the list yet. Add the first employee.')}</Empty>
      ) : list.length === 0 ? (
        <Empty>{t('No one matches.')}</Empty>
      ) : (
        <ul className="emp-grid">
          {list.map((e) => (
            <Card key={e.id} e={e} onOpen={() => setEditing(e.id)} />
          ))}
        </ul>
      )}

      {q.data && q.data.telegrams.length > 0 && <Telegrams list={q.data.telegrams} />}

      {(editing === 'new' || current) && (
        <Editor
          employee={current ?? null}
          offices={offices}
          everyone={all}
          onSaved={(e) => setEditing(e.id)}
          onClose={() => setEditing(null)}
        />
      )}
    </div>
  );
}

// The usernames teachers gave for parents (spec 12.7). A teacher sets their
// own; the office takes one away that isn't theirs.
function Telegrams({ list }: { list: { teacher_id: number; name: string; username: string; confirmed: boolean }[] }) {
  return (
    <details className="card">
      <summary>
        {t('Telegram usernames for parents')} <span className="faint tabular">{list.length}</span>
      </summary>
      <p className="small muted">{t('Teachers set these in their own profile, and parents of their students see them. Open one to check whose it is.')}</p>
      <ul className="emp-slots" style={{ listStyle: 'none', margin: 0, padding: 0 }}>
        {list.map((x) => (
          <li key={x.teacher_id}>
            <TelegramRow teacherId={x.teacher_id} name={x.name} username={x.username} confirmed={x.confirmed} />
          </li>
        ))}
      </ul>
    </details>
  );
}

function TelegramRow({ teacherId, name, username, confirmed }: { teacherId: number; name: string; username: string; confirmed: boolean }) {
  const remove = useRemoveTeacherTelegram();
  return (
    <div className="toolbar" style={{ alignItems: 'center' }}>
      <span>{name}</span>
      <a href={`https://t.me/${username}`} target="_blank" rel="noreferrer noopener">
        @{username}
      </a>
      <span className={`chip ${confirmed ? 'success' : 'plain'}`}>{confirmed ? t('Parents see it') : t('Not confirmed yet')}</span>
      <button
        type="button"
        className="btn small secondary"
        disabled={remove.isPending}
        onClick={() => {
          if (window.confirm(t('Take away {name}’s Telegram username? Parents stop seeing it at once; the teacher can give another.', { name }))) remove.mutate(teacherId);
        }}>
        {t('Take away')}
      </button>
      {remove.isError && (
        <span className="field-error" role="alert">
          {describe(remove.error)}
        </span>
      )}
    </div>
  );
}

function Card({ e, onOpen }: { e: Employee; onOpen: () => void }) {
  const name = properName(e.name);
  const position = positionText(positionOf(e));
  return (
    <li>
      <button type="button" className={`emp-card${e.left_at ? ' left' : ''}`} onClick={onOpen}>
        <PersonPhoto url={e.photo_url} name={name} alt="" />
        <span className="emp-card-text">
          <b className="emp-name">{name}</b>
          {position && <span className="emp-pos">{position}</span>}
          <span className="small faint">{e.office_name ? branch(e.office_name) : t('No branch')}</span>
        </span>
        {(e.teacher || e.hollihop_employee || e.account || e.left_at) && (
          <span className="emp-chips">
            {e.left_at && <span className="chip warning">{t('Left|employee')}</span>}
            {e.teacher && <span className="chip plain">{e.teacher.office ? t('Support teacher account') : t('HolliHop teacher')}</span>}
            {e.hollihop_employee && <span className="chip plain">{t('HolliHop employee')}</span>}
            {e.account && <span className="chip plain">{t('Panel account')}</span>}
          </span>
        )}
      </button>
    </li>
  );
}

// ---- The editor ----

type Slot = 'teacher' | 'employee' | 'account';
type Form = { name: string; office: number | null; position: string; phone: string; note: string } & Record<Slot, EmployeeLink | null>;

const SLOTS: { id: Slot; label: string; find: string }[] = [
  { id: 'teacher', label: msg('Teacher'), find: msg('A teacher, by name') },
  { id: 'employee', label: msg('HolliHop employee'), find: msg('A HolliHop employee, by name') },
  { id: 'account', label: msg('Panel account'), find: msg('A panel account, by name') },
];

const formOf = (e: Employee | null): Form => ({
  name: e?.name ?? '',
  office: e?.office_id ?? null,
  position: e?.position ?? '',
  phone: e ? phoneText(e.phone) : '',
  note: e?.note ?? '',
  teacher: e?.teacher ?? null,
  employee: e?.hollihop_employee ?? null,
  account: e?.account ?? null,
});

const inputOf = (f: Form, left: boolean): EmployeeInput => ({
  name: f.name.trim(),
  office_id: f.office,
  position: f.position.trim(),
  phone: f.phone.trim(),
  note: f.note.trim(),
  teacher_id: f.teacher?.id ?? null,
  employee_id: f.employee?.id ?? null,
  account_id: f.account?.id ?? null,
  left,
});

const sameForm = (a: Form, b: Form) => JSON.stringify(inputOf(a, false)) === JSON.stringify(inputOf(b, false));

/** A person found as what an employee is joined to. */
const linkOf = (p: EmployeePerson): EmployeeLink => ({
  id: p.id,
  name: p.name,
  position: p.type === 'employee' ? p.position : undefined,
  fired: p.fired,
  office: p.type === 'teacher' ? p.office : undefined,
});

function saveProblem(e: unknown): string {
  if (e instanceof ApiError) {
    if (e.code === 'employee_linked') return t('Someone chosen under “Joined to” is another employee’s already. Take them off that employee first.');
    if (e.code === 'unavailable') return t('HolliHop isn’t answering now. Try again in a minute.');
  }
  return describe(e); // invalid_employee: the API's own words
}

function Editor({
  employee,
  offices,
  everyone,
  onSaved,
  onClose,
}: {
  employee: Employee | null; // null: a new one
  offices: { id: number; name: string }[];
  everyone: Employee[];
  onSaved: (e: Employee) => void;
  onClose: () => void;
}) {
  const [form, setForm] = useState<Form>(() => formOf(employee));
  const save = useSaveEmployee();
  const remove = useDeleteEmployee();
  const [problem, setProblem] = useState('');
  const dirty = !sameForm(form, formOf(employee));
  const busy = save.isPending || remove.isPending;
  const set = <K extends keyof Form>(k: K, v: Form[K]) => setForm((f) => ({ ...f, [k]: v }));
  const name = properName(employee?.name || form.name.trim());

  const close = () => {
    if (dirty && !window.confirm(t('Close without saving your changes?'))) return;
    onClose();
  };

  const send = (left: boolean) => {
    setProblem('');
    save.mutate(
      { id: employee?.id ?? null, body: inputOf(form, left) },
      {
        onSuccess: (e) => {
          setForm(formOf(e));
          onSaved(e);
        },
        onError: (e) => setProblem(saveProblem(e)),
      },
    );
  };

  /** Joins someone found, and for a new employee fills the name and branch from them where still empty. */
  const pick = (slot: Slot, p: EmployeePerson) => {
    setForm((f) => {
      const next = { ...f, [slot]: linkOf(p) };
      if (!employee && !f.name.trim()) next.name = properName(p.name);
      if (!employee && f.office === null && p.offices.length === 1) {
        const o = offices.find((x) => x.name.trim().toLowerCase() === p.offices[0]!.trim().toLowerCase());
        if (o) next.office = o.id;
      }
      return next;
    });
  };

  const hhPosition = form.employee?.position ?? '';
  const canSave = form.name.trim() !== '' && (employee === null || dirty) && !busy;

  return (
    <Drawer
      title={employee ? name : t('Add an employee')}
      onClose={close}
      footer={
        <>
          <button type="submit" form="emp-form" className="btn" disabled={!canSave}>
            {save.isPending ? t('Saving…') : employee ? t('Save') : t('Add')}
          </button>
          <button type="button" className="btn secondary" onClick={close}>
            {employee ? t('Close') : t('Cancel')}
          </button>
          {employee && (
            <span className="small faint emp-changed">
              {employee.updated_by
                ? t('Changed {when} by {name}', { when: dateTime(employee.updated_at), name: employee.updated_by })
                : t('Changed {when}', { when: dateTime(employee.updated_at) })}
            </span>
          )}
        </>
      }>
      <PhotoEdit employee={employee} name={name} />

      <form
        id="emp-form"
        className="emp-fields"
        onSubmit={(e) => {
          e.preventDefault();
          if (canSave) send(!!employee?.left_at);
        }}>
        <div className="field wide">
          <label htmlFor="emp-name">{t('Name')}</label>
          <input id="emp-name" className="input" maxLength={120} required data-autofocus={employee ? undefined : true} value={form.name} onChange={(e) => set('name', e.target.value)} />
        </div>
        <div className="field">
          <label htmlFor="emp-office">{t('Branch')}</label>
          <select id="emp-office" className="select" value={form.office ?? ''} onChange={(e) => set('office', e.target.value === '' ? null : Number(e.target.value))}>
            <option value="">{t('No branch')}</option>
            {offices.map((o) => (
              <option key={o.id} value={o.id}>
                {branch(o.name)}
              </option>
            ))}
          </select>
        </div>
        <div className="field">
          <label htmlFor="emp-phone">{t('Phone')}</label>
          <input id="emp-phone" className="input" type="tel" inputMode="tel" autoComplete="off" value={form.phone} onChange={(e) => set('phone', e.target.value)} />
        </div>
        <div className="field wide">
          <label htmlFor="emp-position">{t('Position')}</label>
          <input id="emp-position" className="input" maxLength={80} value={form.position} onChange={(e) => set('position', e.target.value)} />
          {!form.position.trim() && hhPosition && (
            <span className="small faint">{t('Left empty, HolliHop’s is shown: {position}', { position: positionText(hhPosition) })}</span>
          )}
        </div>
        <div className="field wide">
          <label htmlFor="emp-note">{t('Note')}</label>
          <textarea id="emp-note" className="input emp-note" rows={2} maxLength={500} value={form.note} onChange={(e) => set('note', e.target.value)} />
        </div>
      </form>

      <section className="emp-section" aria-labelledby="emp-joined">
        <h3 id="emp-joined" className="emp-section-title">
          {t('Joined to')}
        </h3>
        <p className="small muted emp-section-note">{t('Whom HolliHop or the panel knows them as: that person finds this photo and these details on their profile.')}</p>
        <div className="emp-slots">
          {SLOTS.map((s) => (
            <SlotRow
              key={s.id}
              slot={s}
              value={form[s.id]}
              selfId={employee?.id ?? null}
              everyone={everyone}
              onPick={(p) => pick(s.id, p)}
              onRemove={() => set(s.id, null)}
            />
          ))}
        </div>
      </section>

      {employee?.teacher?.telegram && (
        <section className="emp-section" aria-labelledby="emp-telegram">
          <h3 id="emp-telegram" className="emp-section-title">
            {t('Telegram for parents')}
          </h3>
          <TelegramRow teacherId={employee.teacher.id} name={name} username={employee.teacher.telegram.username} confirmed={employee.teacher.telegram.confirmed} />
        </section>
      )}

      {problem && (
        <div className="field-error" role="alert">
          {problem}
        </div>
      )}

      {employee && (
        <section className="emp-status" aria-label={t('Status')}>
          <span className="emp-status-text small muted">
            {employee.left_at
              ? t('Marked as left on {date}.', { date: formatDay(schoolDayOf(employee.left_at), { month: 'long', year: true }) })
              : t('Working here.')}
          </span>
          <button type="button" className="btn secondary small" disabled={busy || form.name.trim() === ''} onClick={() => send(!employee.left_at)}>
            {employee.left_at ? t('Working again') : t('Mark as left')}
          </button>
          <button
            type="button"
            className="btn danger small"
            disabled={busy}
            onClick={() => {
              if (!window.confirm(t('Remove {name} from the employees? Their own photo goes with them; a teacher’s portrait stays.', { name }))) return;
              setProblem('');
              remove.mutate(employee.id, { onSuccess: onClose, onError: (e) => setProblem(describe(e)) });
            }}>
            {t('Remove employee')}
          </button>
        </section>
      )}
    </Drawer>
  );
}

/** The photo, large, with Upload or Replace and Remove; a new employee is saved first. */
function PhotoEdit({ employee, name }: { employee: Employee | null; name: string }) {
  const set = useSetEmployeePhoto();
  const remove = useRemoveEmployeePhoto();
  const input = useRef<HTMLInputElement>(null);
  const [problem, setProblem] = useState('');
  const busy = set.isPending || remove.isPending;
  const photo = employee?.photo_url ?? null;
  const portrait = !!employee?.portrait && !!photo;

  const choose = async (file: File | undefined) => {
    if (!file || !employee) return;
    setProblem('');
    try {
      const image = await portraitJpeg(file);
      await set.mutateAsync({ id: employee.id, image });
    } catch (e) {
      setProblem(photoProblem(e));
    }
  };

  return (
    <section className="emp-photo-edit" aria-label={t('Photo')}>
      <PersonPhoto url={photo} name={name || '?'} alt={photo ? t('{name}’s photo', { name }) : ''} className="large" />
      <div className="emp-photo-side">
        {employee ? (
          <>
            <span className="toolbar">
              <button
                type="button"
                className="btn secondary small"
                disabled={busy}
                onClick={() => {
                  if (portrait && !window.confirm(t('Replace {name}’s portrait on the results board and in the app with a new photo?', { name }))) return;
                  input.current?.click();
                }}>
                {set.isPending ? t('Uploading…') : photo ? t('Replace') : t('Upload')}
              </button>
              {photo && (
                <button
                  type="button"
                  className="btn danger small"
                  disabled={busy}
                  onClick={() => {
                    const ask = portrait
                      ? t('Remove {name}’s photo? It is their portrait too, so it goes from the results board and the app.', { name })
                      : t('Remove {name}’s photo?', { name });
                    if (window.confirm(ask)) remove.mutate(employee.id, { onError: (e) => setProblem(photoProblem(e)) });
                  }}>
                  {t('Remove')}
                </button>
              )}
            </span>
            {portrait ? (
              <span className="small muted">{t('This photo is also their portrait on the results board and in the app.')}</span>
            ) : employee.teacher && !photo ? (
              <span className="small muted">{t('A photo added here becomes their portrait on the results board and in the app.')}</span>
            ) : null}
            <span className="small faint">{t('Cropped to 3 by 4, like the portraits.')}</span>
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
          </>
        ) : (
          <span className="small muted">{t('Add the employee first, then their photo.')}</span>
        )}
        {problem && (
          <span className="small field-error" role="alert">
            {problem}
          </span>
        )}
      </div>
    </section>
  );
}

/** One of the three people an employee can be joined to: who it is, with Remove, or Choose to find them. */
function SlotRow({
  slot,
  value,
  selfId,
  everyone,
  onPick,
  onRemove,
}: {
  slot: (typeof SLOTS)[number];
  value: EmployeeLink | null;
  selfId: number | null;
  everyone: Employee[];
  onPick: (p: EmployeePerson) => void;
  onRemove: () => void;
}) {
  const [finding, setFinding] = useState(false);
  return (
    <div className="emp-slot">
      <span className="emp-slot-label">{t(slot.label)}</span>
      {value ? (
        <div className="emp-who">
          <span className="emp-who-name">
            <b>{properName(value.name)}</b>
            {slot.id === 'employee' && value.position && <span className="small faint">{positionText(value.position)}</span>}
          </span>
          {value.office && <span className="chip plain">{t('Support teacher account')}</span>}
          {value.fired && <span className="chip plain">{t('Fired')}</span>}
          <button type="button" className="btn link" onClick={onRemove}>
            {t('Remove')}
          </button>
        </div>
      ) : finding ? (
        <Finder
          slot={slot}
          selfId={selfId}
          everyone={everyone}
          onPick={(p) => {
            onPick(p);
            setFinding(false);
          }}
          onCancel={() => setFinding(false)}
        />
      ) : (
        <div className="emp-who">
          <span className="emp-who-name small faint">{t('Not joined')}</span>
          <button type="button" className="btn secondary small" onClick={() => setFinding(true)}>
            {t('Choose|action')}
          </button>
        </div>
      )}
    </div>
  );
}

/** Finds the people of the slot's kind by name; one joined to another employee is shown but can't be chosen. */
function Finder({
  slot,
  selfId,
  everyone,
  onPick,
  onCancel,
}: {
  slot: (typeof SLOTS)[number];
  selfId: number | null;
  everyone: Employee[];
  onPick: (p: EmployeePerson) => void;
  onCancel: () => void;
}) {
  const [q, setQ] = useState('');
  const term = useDeferredValue(q.trim().replace(/\s+/g, ' '));
  const people = useEmployeePeople(term);
  const found = (people.data?.people ?? []).filter((p) => p.type === slot.id);
  // HolliHop didn't answer: its employees are missing, the rest still came.
  const missing = slot.id === 'employee' && people.data?.employees_missing === true;

  const detail = (p: EmployeePerson) => {
    const where = andList(p.offices.map(branch));
    if (slot.id === 'employee') return [positionText(p.position), where].filter(Boolean).join(', ');
    if (slot.id === 'account') return p.position; // the username
    return where;
  };

  return (
    <div className="emp-finder">
      <div className="emp-finder-bar">
        <input
          className="input"
          type="search"
          autoFocus
          autoComplete="off"
          placeholder={t(slot.find)}
          aria-label={t(slot.find)}
          value={q}
          onChange={(e) => setQ(e.target.value)}
          onKeyDown={(e) => {
            if (e.key !== 'Escape') return;
            // Escape leaves the search, not the editor.
            e.preventDefault();
            e.stopPropagation();
            onCancel();
          }}
        />
        <button type="button" className="btn link" onClick={onCancel}>
          {t('Cancel')}
        </button>
      </div>
      {term.length < 2 ? (
        <span className="small faint">{t('Two letters of the name at least.')}</span>
      ) : people.isPending ? (
        <span className="small muted">{t('Searching…')}</span>
      ) : people.isError ? (
        <span className="field-error">{describe(people.error)}</span>
      ) : missing ? (
        <span className="field-error">{t('HolliHop isn’t answering now. Try again in a minute.')}</span>
      ) : found.length === 0 ? (
        <span className="small muted">{t('No one found.')}</span>
      ) : (
        <div className={`results${people.isPlaceholderData ? ' emp-stale' : ''}`} role="listbox" aria-label={t(slot.label)}>
          {found.map((p) => {
            const taken = p.staff_id !== null && p.staff_id !== selfId;
            const owner = taken ? everyone.find((e) => e.id === p.staff_id) : undefined;
            const line = detail(p);
            return (
              <button key={p.id} type="button" role="option" aria-selected={false} className="result" disabled={taken} onClick={() => onPick(p)}>
                <span className="emp-who-name">
                  <span>{properName(p.name)}</span>
                  {line && <span className="small faint">{line}</span>}
                </span>
                <span className="emp-result-chips">
                  {p.office && <span className="chip plain">{t('Support teacher account')}</span>}
                  {p.fired && <span className="chip plain">{t('Fired')}</span>}
                  {taken && (
                    <span className="chip warning">{owner ? t('Joined to {name}', { name: properName(owner.name) }) : t('Joined to another employee')}</span>
                  )}
                </span>
              </button>
            );
          })}
        </div>
      )}
    </div>
  );
}
