import type { ReactNode } from 'react';
import { Link } from 'react-router';

import { ApiError } from '../api/client';
import { ErrorNotice, Notice } from '../components/ui';
import { t } from '../i18n';

/** Why a number was refused, with the way on when there is one (spec 36.6). children: a button for a HolliHop teacher. */
export function PhoneNotice({ error, title, children }: { error: unknown; title: string; children?: (teacher: { id: number; name: string }) => ReactNode }) {
  const teacher = error instanceof ApiError ? error.more?.teacher : undefined;
  if (!(error instanceof ApiError) || !teacher) return <ErrorNotice error={error} title={title} />;
  const page = <Link to={`/support/teachers/${teacher.id}`}>{t('Open their page')}</Link>;
  switch (error.code) {
    case 'phone_hollihop_teacher':
      return (
        <Notice tone="warning" title={title}>
          <p style={{ margin: '0 0 10px' }}>{t('HolliHop has a teacher with this phone: {name}. Choose them from HolliHop instead.', { name: teacher.name })}</p>
          {children?.(teacher)}
        </Notice>
      );
    case 'phone_support_teacher':
      return (
        <Notice tone="warning" title={title}>
          {t('This is the phone of {name}, a support teacher already.', { name: teacher.name })} {page}
        </Notice>
      );
    case 'phone_switched_off':
      return (
        <Notice tone="warning" title={title}>
          {t('This is the phone of {name}, whose account is switched off. Switch it on instead of making a new one.', { name: teacher.name })} {page}
        </Notice>
      );
    default:
      return <ErrorNotice error={error} title={title} />;
  }
}
