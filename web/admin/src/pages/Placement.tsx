import { useQuery } from '@tanstack/react-query';
import { useState } from 'react';
import { CSRF } from '../api/client';
import { t } from '../i18n';
import { Loading } from '../components/ui';

type Lead = {
  id: number;
  first: string;
  last: string;
  phone: string;
  subject: 'math' | 'english';
  started: string;
  level: string | null;
  score: number | null;
};
export function PlacementPage() {
  const [pages, setPages] = useState([0]);
  const before = pages[pages.length - 1];
  const list = useQuery({
    queryKey: ['placement-contacts', before],
    queryFn: async (): Promise<Lead[]> => {
      const res = await fetch('/v1/admin/placement?before=' + before, { headers: CSRF });
      if (!res.ok) throw new Error('placement');
      return res.json();
    },
    refetchInterval: 30000,
    gcTime: 0,
  });
  return (
    <div className="stack">
      <div className="page-head">
        <h1>{t('Level Check contacts')}</h1>
      </div>
      {list.isPending ? (
        <Loading />
      ) : list.isError ? (
        <button onClick={() => void list.refetch()}>{t('Reload contacts')}</button>
      ) : (
        <>
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>{t('Submitted at')}</th>
                  <th>{t('Student name')}</th>
                  <th>{t('Contact number')}</th>
                  <th>{t('Test subject')}</th>
                  <th>{t('Placement result')}</th>
                </tr>
              </thead>
              <tbody>
                {list.data.map((a) => (
                  <tr key={a.id}>
                    <td>{new Date(a.started).toLocaleString()}</td>
                    <td>
                      {a.first} {a.last}
                    </td>
                    <td>
                      <a href={'tel:' + a.phone}>{a.phone}</a>
                    </td>
                    <td>{a.subject === 'math' ? t('Math') : t('English')}</td>
                    <td>
                      {a.score === null
                        ? t('Awaiting result')
                        : a.score + ' / 800 · ' + (a.level === 'pre-sat' ? t('Pre-SAT') : a.level === 'advanced' ? t('Advanced') : t('Foundation'))}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          {!list.data.length && <p>{t('No Level Check contacts yet')}</p>}
          <div>
            <button disabled={pages.length === 1} onClick={() => setPages(pages.slice(0, -1))}>
              {t('Newer contacts')}
            </button>{' '}
            <button disabled={list.data.length < 50} onClick={() => setPages([...pages, list.data[49]!.id])}>
              {t('Older contacts')}
            </button>
          </div>
        </>
      )}
    </div>
  );
}
