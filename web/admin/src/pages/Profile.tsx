import { UserRound } from 'lucide-react';

import { useMe } from '../api/hooks';
import { PageIcon } from '../components/ui';
import { andList, t } from '../i18n';
import { ROLE_NAME } from '../lib/nav';
import { branch, properName } from '../lib/names';
import { phoneText, positionText } from '../staff/people';
import { PersonPhoto } from '../staff/Photo';

// The signed-in person's own page (spec 44), for every role: their photo and
// who they are on the school's employees' list, as the office keeps it on the
// Employees page, then what they are in the panel. Opened from their name in
// the sidebar's foot (the top bar's, for an examiner). Nothing here is edited
// by them: the office sets the photo and the details.

export function ProfilePage() {
  const me = useMe().data;
  if (!me) return null; // the shell signs them in first
  const employee = me.employee ?? null;
  const name = properName(employee?.name || me.name);
  const photo = me.photo_url ?? null;
  const position = employee ? positionText(employee.position) : '';

  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>
            <PageIcon icon={UserRound} />
            {t('Your profile')}
          </h1>
        </div>
      </div>
      <section className="card profile">
        <div className="profile-photo">
          <PersonPhoto url={photo} name={name} alt={photo ? t('{name}’s photo', { name }) : ''} className="large" />
          {!photo && <p className="small muted">{t('Your photo is set by the office.')}</p>}
        </div>
        <div className="profile-text">
          <h2 className="profile-name">{name}</h2>
          {employee && (position || employee.office || employee.phone) && (
            <dl className="profile-facts">
              {position && (
                <div>
                  <dt>{t('Position')}</dt>
                  <dd>{position}</dd>
                </div>
              )}
              {employee.office && (
                <div>
                  <dt>{t('Branch')}</dt>
                  <dd>{branch(employee.office)}</dd>
                </div>
              )}
              {employee.phone && (
                <div>
                  <dt>{t('Phone')}</dt>
                  <dd className="tabular">{phoneText(employee.phone)}</dd>
                </div>
              )}
            </dl>
          )}
          <h3 className="emp-section-title">{t('In the panel')}</h3>
          <dl className="profile-facts">
            <div>
              <dt>{t('Role')}</dt>
              <dd>{t(ROLE_NAME[me.role])}</dd>
            </div>
            <div>
              <dt>{t('Branches')}</dt>
              <dd>{me.all_branches ? t('All branches') : andList(me.offices.map((o) => branch(o.name)))}</dd>
            </div>
          </dl>
          {!employee && <p className="small muted">{t('The office hasn’t put you on the employees’ list yet.')}</p>}
        </div>
      </section>
    </div>
  );
}
