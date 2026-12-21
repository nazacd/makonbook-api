import { useMemo } from 'react';

import { useExamOptions } from '../api/hooks';
import { ErrorNotice } from '../components/ui';
import { t } from '../i18n';

/** Every group an examiner may choose, by branch. */
export function GroupPicker({ value, onChange }: { value: number | undefined; onChange: (id: number | undefined) => void }) {
  const options = useExamOptions();
  const byOffice = useMemo(() => {
    const out = new Map<string, { id: number; name: string }[]>();
    for (const g of options.data?.groups ?? []) {
      const office = g.office ?? t('No branch');
      out.set(office, [...(out.get(office) ?? []), { id: g.id, name: g.name }]);
    }
    return [...out.entries()].sort(([a], [b]) => a.localeCompare(b));
  }, [options.data]);
  if (options.isError) return <ErrorNotice error={options.error} title={t('Couldn’t load the groups')} />;
  return (
    <select className="select" value={value ?? ''} onChange={(e) => onChange(e.target.value === '' ? undefined : Number(e.target.value))} aria-label={t('Group')} disabled={options.isPending}>
      <option value="">{options.isPending ? t('Loading groups…') : t('Choose a group')}</option>
      {byOffice.map(([office, groups]) => (
        <optgroup key={office} label={office}>
          {groups.map((g) => (
            <option key={g.id} value={g.id}>
              {g.name}
            </option>
          ))}
        </optgroup>
      ))}
    </select>
  );
}
