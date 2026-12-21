import { EVERYWHERE, type Place, type PlaceOptions } from '../api/hooks';
import { msg, t } from '../i18n';
import { branch } from '../lib/names';

// The place filter of both statistics pages (spec 38.5): every department,
// Online, or Offline; then, for Offline, a region; then, when the region
// has more than one, a branch. Online has neither: it is one department.
// Offices left out (Drujba, AP…) are never offered; they count nowhere.
// Where Online isn't offered (the bonuses, which it has none of), All and
// Offline are the same, so the regions and branches come at once.

const DEPT: Record<Place['dept'], string> = { '': msg('All'), online: msg('Online'), offline: msg('Offline') };

/** The place in the address: ?dept=online|offline&region=&office=. */
export function readPlace(params: URLSearchParams): Place {
  const dept = params.get('dept');
  const id = (k: string) => {
    const v = params.get(k);
    return v && /^\d+$/.test(v) ? Number(v) : 0;
  };
  return { dept: dept === 'online' || dept === 'offline' ? dept : '', region: id('region'), office: id('office') };
}

/** Writes the place into the address, leaving out what is all. */
export function writePlace(params: URLSearchParams, p: Place) {
  for (const [k, v] of [
    ['dept', p.dept],
    ['region', p.region],
    ['office', p.office],
  ] as const) {
    if (v) params.set(k, String(v));
    else params.delete(k);
  }
}

/** "Online", "Tashkent", "Novza"; "" for every department. */
export function placeName(p: Place, o: PlaceOptions | undefined): string {
  if (p.office > 0) {
    if (o?.online.some((b) => b.id === p.office)) return t('Online');
    const all = [...(o?.regions.flatMap((r) => r.branches) ?? []), ...(o?.unplaced ?? [])];
    const b = all.find((x) => x.id === p.office);
    return b ? branch(b.name) : t('one branch');
  }
  if (p.region > 0) return o?.regions.find((r) => r.id === p.region)?.name ?? t('one region');
  return p.dept ? t(DEPT[p.dept]) : '';
}

export const isEverywhere = (p: Place) => !p.dept && !p.region && !p.office;

/**
 * The department as a segmented control, and the region and branch menus
 * an offline choice opens. `place` is what the page shows (the API's own
 * reading of the address, so an old ?office= link shows its department).
 */
export function PlaceFilter({ place, options, onChange }: { place: Place; options: PlaceOptions | undefined; onChange: (next: Place) => void }) {
  if (!options) return null;
  const regions = options.regions.filter((r) => r.branches.length > 0);
  const depts = (['', 'online', 'offline'] as const).filter((d) => d !== 'online' || options.online.length > 0).filter((d) => d !== 'offline' || regions.length > 0 || options.unplaced.length > 0);
  if (depts.length < 2 && !place.dept) return null;
  // No Online: every department is Offline, and no department is chosen.
  const offlineOnly = options.online.length === 0;
  const offline = place.dept === 'offline' || offlineOnly;
  const unplaced = options.unplaced.find((b) => b.id === place.office);
  // With one region and nothing unplaced, the region is the whole of Offline:
  // its branches are offered at once.
  const only = regions.length === 1 && options.unplaced.length === 0 ? regions[0] : undefined;
  const region = regions.find((r) => r.id === place.region) ?? (offline && !unplaced ? only : undefined);
  const regionChoices = regions.length + options.unplaced.length;
  return (
    <>
      {!offlineOnly && (
        <div className="seg" role="group" aria-label={t('Department')}>
          {depts.map((d) => {
            const on = place.dept === d;
            return (
              <button key={d || 'all'} type="button" className={on ? 'on' : ''} aria-pressed={on} onClick={() => !on && onChange(d ? { ...EVERYWHERE, dept: d } : EVERYWHERE)}>
                {t(DEPT[d])}
              </button>
            );
          })}
        </div>
      )}
      {offline && regionChoices > 1 && !only && (
        <label>
          <span className="visually-hidden">{t('Region')}</span>
          <select
            className="select"
            value={unplaced ? `o${unplaced.id}` : place.region ? `r${place.region}` : ''}
            onChange={(e) => {
              const v = e.target.value;
              if (v.startsWith('o')) onChange({ dept: 'offline', region: 0, office: Number(v.slice(1)) });
              else if (!v && offlineOnly) onChange(EVERYWHERE);
              else onChange({ dept: 'offline', region: v ? Number(v.slice(1)) : 0, office: 0 });
            }}>
            <option value="">{t('Every region')}</option>
            {regions.map((r) => (
              <option key={r.id} value={`r${r.id}`}>
                {r.name}
              </option>
            ))}
            {options.unplaced.length > 0 && (
              <optgroup label={t('No region yet')}>
                {options.unplaced.map((b) => (
                  <option key={b.id} value={`o${b.id}`}>
                    {branch(b.name)}
                  </option>
                ))}
              </optgroup>
            )}
          </select>
        </label>
      )}
      {region && region.branches.length > 1 && (
        <label>
          <span className="visually-hidden">{t('Branch')}</span>
          <select
            className="select"
            value={place.office || ''}
            onChange={(e) => {
              const office = Number(e.target.value) || 0;
              // Every branch of the only region is all of Offline.
              if (!office && region === only && offlineOnly) onChange(EVERYWHERE);
              else onChange({ dept: 'offline', region: office || region !== only ? region.id : 0, office });
            }}>
            <option value="">{regions.length > 1 ? t('Every branch in {region}', { region: region.name }) : t('Every branch')}</option>
            {region.branches.map((b) => (
              <option key={b.id} value={b.id}>
                {branch(b.name)}
              </option>
            ))}
          </select>
        </label>
      )}
    </>
  );
}
