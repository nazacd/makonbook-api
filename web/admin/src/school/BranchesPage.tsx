import { MapPin, Plus } from 'lucide-react';
import { useState } from 'react';

import { useAddRegion, useDeleteRegion, usePlaceOffice, usePlaces, useRenameRegion, type Department, type PlacedOffice, type PlacesListing } from '../api/hooks';
import { Empty, ErrorNotice, Loading, Notice, PageIcon } from '../components/ui';
import { branch } from '../lib/names';
import { plural } from '../results/common';

// Departments, regions and branches (spec 38.5): where each of HolliHop's
// offices counts on both statistics pages. Online is a department of its
// own; an offline branch sits in a region; an office left out (Drujba, AP…)
// counts nowhere. An office nobody placed yet counts as offline with no
// region, and comes first.

const DEPARTMENT: Record<Department, string> = { offline: 'Offline branch', online: 'Online department', excluded: 'Left out' };

export function BranchesPage() {
  const q = usePlaces();
  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>
            <PageIcon icon={MapPin} />
            Branches
          </h1>
          <p className="muted">
            Where each office counts in the school overview and the SAT results: the Online department, an offline branch in its region, or left out of every figure.
            Both pages follow a change at once.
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
        <Notice tone="warning" title={`${plural(unplaced.length, 'office')} not placed yet`}>
          Until placed, {unplaced.length === 1 ? 'it counts' : 'they count'} as an offline branch with no region. Choose where{' '}
          {unplaced.length === 1 ? 'it belongs' : 'each belongs'} below.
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
        <h2>Offices</h2>
        <p className="small muted">HolliHop’s offices now and before, and those SAT results were credited in.</p>
      </div>
      {place.isError && <ErrorNotice error={place.error} title="Not changed" />}
      {list.offices.length === 0 ? (
        <Empty>No offices yet: they come with HolliHop’s first reading.</Empty>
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
  const name = branch(o.name) || `Office ${o.id}`;
  return (
    <li className={`br-office${o.placed ? '' : ' unplaced'}`}>
      <span className="br-office-name">
        <b>{name}</b>
        {o.placed ? (
          o.set_by && <small className="faint">Placed by {o.set_by === 'seed' ? 'the first setup' : o.set_by}</small>
        ) : (
          <span className="chip warning">Not placed yet</span>
        )}
      </span>
      <label>
        <span className="visually-hidden">{name}: department</span>
        <select
          className="select"
          disabled={busy}
          value={o.placed ? o.department : ''}
          onChange={(e) => onChange(e.target.value as Department, e.target.value === 'offline' ? o.region_id : null)}>
          {!o.placed && <option value="">Choose…</option>}
          {(['offline', 'online', 'excluded'] as const).map((d) => (
            <option key={d} value={d}>
              {DEPARTMENT[d]}
            </option>
          ))}
        </select>
      </label>
      <label>
        <span className="visually-hidden">{name}: region</span>
        {o.department === 'offline' ? (
          <select className="select" disabled={busy} value={o.region_id ?? ''} onChange={(e) => onChange('offline', e.target.value === '' ? null : Number(e.target.value))}>
            <option value="">No region yet</option>
            {list.regions.map((r) => (
              <option key={r.id} value={r.id}>
                {r.name}
              </option>
            ))}
          </select>
        ) : (
          <span className="small muted br-none">{o.department === 'online' ? 'No region: one department' : 'Counts nowhere'}</span>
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
        <h2>Regions</h2>
        <p className="small muted">The offline branches’ regions, for the statistics’ filter: Offline, then a region, then a branch when it has more than one.</p>
      </div>
      {error && <ErrorNotice error={error} title="Not changed" />}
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
        <input className="input" placeholder="A new region, as Samarkand" aria-label="New region" value={name} onChange={(e) => setName(e.target.value)} />
        <button type="submit" className="btn secondary small" disabled={!name.trim() || add.isPending}>
          <Plus size={14} aria-hidden /> Add the region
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
          <input className="input" autoFocus aria-label={`New name for ${name}`} value={value} onChange={(e) => setValue(e.target.value)} />
          <button type="submit" className="btn small" disabled={rename.isPending}>
            Save
          </button>
          <button type="button" className="btn secondary small" onClick={() => (setEditing(false), setValue(name))}>
            Cancel
          </button>
          {rename.isError && <ErrorNotice error={rename.error} title="Not renamed" />}
        </form>
      ) : (
        <>
          <span>
            <b>{name}</b> <span className="small muted">{branches === 0 ? 'no branches' : plural(branches, 'branch', 'branches')}</span>
          </span>
          <span className="toolbar">
            <button type="button" className="btn secondary small" onClick={() => setEditing(true)}>
              Rename
            </button>
            <button
              type="button"
              className="btn danger small"
              disabled={busy || branches > 0}
              title={branches > 0 ? 'Move its branches to another region first' : undefined}
              onClick={onRemove}>
              Remove
            </button>
          </span>
        </>
      )}
    </li>
  );
}
