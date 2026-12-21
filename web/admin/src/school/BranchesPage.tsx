import { MapPin, Plus } from 'lucide-react';
import { useState } from 'react';

import { useAddRegion, useDeleteRegion, usePlaceOffice, usePlaces, useRenameRegion, type Department, type PlacedOffice, type PlacesListing } from '../api/hooks';
import { Empty, ErrorNotice, Loading, Notice, PageIcon } from '../components/ui';
import { msg, t, tn } from '../i18n';
import { branch } from '../lib/names';

// Departments, regions and branches (spec 38.5): where each of HolliHop's
// offices counts on both statistics pages. Online is a department of its
// own; an offline branch sits in a region; an office left out (Drujba, AP…)
// counts nowhere. An office nobody placed yet counts as offline with no
// region, and comes first.

const DEPARTMENT: Record<Department, string> = { offline: msg('Offline branch'), online: msg('Online department'), excluded: msg('Left out') };

export function BranchesPage() {
  const q = usePlaces();
  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>
            <PageIcon icon={MapPin} />
            {t('Branches')}
          </h1>
          <p className="muted">
            {t(
              'Where each office counts in the school overview and the SAT results: the Online department, an offline branch in its region, or left out of every figure. Both pages follow a change at once.',
            )}
          </p>
        </div>
      </div>
      {q.isPending ? <Loading /> : q.isError ? <ErrorNotice error={q.error} /> : <Body list={q.data} />}
    </div>
  );
}

function Body({ list }: { list: PlacesListing }) {
  const unplaced = list.offices.filter((o) => !o.placed);
  return (
    <>
      {unplaced.length > 0 && (
        <Notice tone="warning" title={tn(unplaced.length, '{n} office not placed yet', '{n} offices not placed yet')}>
          {tn(
            unplaced.length,
            'Until placed, it counts as an offline branch with no region. Choose where it belongs below.',
            'Until placed, they count as an offline branch with no region. Choose where each belongs below.',
          )}
        </Notice>
      )}
      <Offices list={list} />
      <Regions list={list} />
    </>
  );
}

function Offices({ list }: { list: PlacesListing }) {
  const place = usePlaceOffice();
  return (
    <section className="card stack" style={{ gap: 12 }}>
      <div>
        <h2>{t('Offices')}</h2>
        <p className="small muted">{t('HolliHop’s offices now and before, and the ones SAT results were credited to.')}</p>
      </div>
      {place.isError && <ErrorNotice error={place.error} title={t('Not changed')} />}
      {list.offices.length === 0 ? (
        <Empty>{t('No offices yet: they come with HolliHop’s first reading.')}</Empty>
      ) : (
        <ul className="br-offices">
          {list.offices.map((o) => (
            <OfficeRow key={o.id} o={o} list={list} busy={place.isPending && place.variables?.id === o.id} onChange={(department, region) => place.mutate({ id: o.id, department, region })} />
          ))}
        </ul>
      )}
    </section>
  );
}

function OfficeRow({ o, list, busy, onChange }: { o: PlacedOffice; list: PlacesListing; busy: boolean; onChange: (d: Department, region: number | null) => void }) {
  const name = branch(o.name) || t('Office {id}', { id: o.id });
  return (
    <li className={`br-office${o.placed ? '' : ' unplaced'}`}>
      <span className="br-office-name">
        <b>{name}</b>
        {o.placed ? (
          o.set_by && <small className="faint">{o.set_by === 'seed' ? t('Placed by the first setup') : t('Placed by {who}', { who: o.set_by })}</small>
        ) : (
          <span className="chip warning">{t('Not placed yet')}</span>
        )}
      </span>
      <label>
        <span className="visually-hidden">{t('{name}: department', { name })}</span>
        <select
          className="select"
          disabled={busy}
          value={o.placed ? o.department : ''}
          onChange={(e) => onChange(e.target.value as Department, e.target.value === 'offline' ? o.region_id : null)}>
          {!o.placed && <option value="">{t('Choose…')}</option>}
          {(['offline', 'online', 'excluded'] as const).map((d) => (
            <option key={d} value={d}>
              {t(DEPARTMENT[d])}
            </option>
          ))}
        </select>
      </label>
      <label>
        <span className="visually-hidden">{t('{name}: region', { name })}</span>
        {o.department === 'offline' ? (
          <select className="select" disabled={busy} value={o.region_id ?? ''} onChange={(e) => onChange('offline', e.target.value === '' ? null : Number(e.target.value))}>
            <option value="">{t('No region yet')}</option>
            {list.regions.map((r) => (
              <option key={r.id} value={r.id}>
                {r.name}
              </option>
            ))}
          </select>
        ) : (
          <span className="small muted br-none">{o.department === 'online' ? t('No region: one department') : t('Counts nowhere')}</span>
        )}
      </label>
    </li>
  );
}

function Regions({ list }: { list: PlacesListing }) {
  const add = useAddRegion();
  const remove = useDeleteRegion();
  const [name, setName] = useState('');
  const error = add.error ?? remove.error;
  return (
    <section className="card stack" style={{ gap: 12 }}>
      <div>
        <h2>{t('Regions')}</h2>
        <p className="small muted">{t('The offline branches’ regions, for the statistics’ filter: Offline, then a region, then a branch when it has more than one.')}</p>
      </div>
      {error && <ErrorNotice error={error} title={t('Not changed')} />}
      <ul className="br-regions">
        {list.regions.map((r) => (
          <RegionRow key={r.id} id={r.id} name={r.name} branches={r.branches} busy={remove.isPending} onRemove={() => remove.mutate(r.id)} />
        ))}
      </ul>
      <form
        className="toolbar"
        onSubmit={(e) => {
          e.preventDefault();
          if (name.trim()) add.mutate(name.trim(), { onSuccess: () => setName('') });
        }}>
        <input className="input" placeholder={t('A new region, such as Samarkand')} aria-label={t('New region')} value={name} onChange={(e) => setName(e.target.value)} />
        <button type="submit" className="btn secondary small" disabled={!name.trim() || add.isPending}>
          <Plus size={14} aria-hidden /> {t('Add the region')}
        </button>
      </form>
    </section>
  );
}

function RegionRow({ id, name, branches, busy, onRemove }: { id: number; name: string; branches: number; busy: boolean; onRemove: () => void }) {
  const rename = useRenameRegion();
  const [editing, setEditing] = useState(false);
  const [value, setValue] = useState(name);
  return (
    <li className="br-region">
      {editing ? (
        <form
          className="toolbar"
          onSubmit={(e) => {
            e.preventDefault();
            if (value.trim() && value.trim() !== name) rename.mutate({ id, name: value.trim() }, { onSuccess: () => setEditing(false) });
            else setEditing(false);
          }}>
          <input className="input" autoFocus aria-label={t('New name for {name}', { name })} value={value} onChange={(e) => setValue(e.target.value)} />
          <button type="submit" className="btn small" disabled={rename.isPending}>
            {t('Save')}
          </button>
          <button type="button" className="btn secondary small" onClick={() => (setEditing(false), setValue(name))}>
            {t('Cancel')}
          </button>
          {rename.isError && <ErrorNotice error={rename.error} title={t('Not renamed')} />}
        </form>
      ) : (
        <>
          <span>
            <b>{name}</b> <span className="small muted">{branches === 0 ? t('no branches') : tn(branches, '{n} branch', '{n} branches')}</span>
          </span>
          <span className="toolbar">
            <button type="button" className="btn secondary small" onClick={() => setEditing(true)}>
              {t('Rename')}
            </button>
            <button
              type="button"
              className="btn danger small"
              disabled={busy || branches > 0}
              title={branches > 0 ? t('Move its branches to another region first') : undefined}
              onClick={onRemove}>
              {t('Remove')}
            </button>
          </span>
        </>
      )}
    </li>
  );
}
