import { ChevronDown, LogOut, Moon, Sun, type LucideIcon } from 'lucide-react';
import { useState, type ReactNode } from 'react';
import { Link, Navigate, NavLink, Outlet, useLocation } from 'react-router';

import { useArenaModeration, useMe, useSignOut, type Profile } from '../api/hooks';
import { homeOf, LAYOUT, layoutFor, placeOf, scopeLine, tabsFor, type Area } from '../lib/nav';
import { useNow } from '../lib/now';
import { useTheme } from '../lib/theme';
import { useWork, workCount } from '../exams/common';
import { initials } from '../lib/names';
import { t, tn } from '../i18n';
import { SignIn } from '../pages/SignIn';
import { Wordmark } from './brand/Logo';
import { LangSwitch } from './LangSwitch';
import { ErrorNotice, Loading, Notice } from './ui';

// Signed out, every address shows the sign-in form; signed in, the panel of
// the person's role (lib/nav.ts): a floating sidebar of areas, the rarely
// used ones folded under More, beside the page, whose area's other pages are
// tabs above it. An examiner has no sidebar: a bar along the top, opening
// on To do.

const MORE_KEY = 'mb.admin.more';

/** How many wait, beside a menu's word; nothing for none. */
function Badge({ n }: { n: number }) {
  if (n === 0) return null;
  return (
    <span className="nav-badge" aria-label={', ' + tn(n, '{n} waiting', '{n} waiting')}>
      {n}
    </span>
  );
}

function Item({ area, me, active, waiting }: { area: Area; me: Profile; active: boolean; waiting: number }) {
  const I: LucideIcon = area.icon;
  return (
    <Link to={tabsFor(me, area)[0]?.to ?? '/'} className={active ? 'active' : undefined} aria-current={active ? 'page' : undefined}>
      <I size={18} strokeWidth={1.9} aria-hidden />
      <span>{t(area.label)}</span>
      <Badge n={waiting} />
    </Link>
  );
}

function Foot({ me }: { me: Profile }) {
  const signOut = useSignOut();
  const { dark, toggle } = useTheme();
  return (
    <div className="sidebar-foot">
      <Link to="/profile" className="who" aria-label={t('Your profile')} title={t('Your profile')}>
        <span className="who-avatar" aria-hidden>
          {me.photo_url ? <img src={me.photo_url} alt="" /> : initials(me.name)}
        </span>
        <div className="who-text">
          <div>{me.name}</div>
          <div className="small faint">{scopeLine(me)}</div>
        </div>
      </Link>
      <div className="foot-row">
        <LangSwitch />
        <button className="icon-btn" onClick={toggle} aria-label={dark ? t('Light mode') : t('Dark mode')} title={dark ? t('Light mode') : t('Dark mode')}>
          {dark ? <Sun size={17} /> : <Moon size={17} />}
        </button>
      </div>
      <button className="btn secondary small foot-signout" onClick={() => signOut.mutate()} disabled={signOut.isPending} title={t('Sign out')}>
        <LogOut size={15} aria-hidden /> <span>{t('Sign out')}</span>
      </button>
    </div>
  );
}

/** The page, or a notice when its area isn't the person's; tabs above it when the area has several. */
function Page({ me }: { me: Profile }) {
  const { pathname } = useLocation();
  const place = placeOf(pathname);
  if (place && !me.rights.includes(place.tab.right)) {
    return (
      <Notice tone="warning" title={t('Not in your panel')}>
        {t('Your role doesn’t open this page.')} <Link to={homeOf(me)}>{t('Back to your first page')}</Link>
      </Notice>
    );
  }
  const tabs = place ? tabsFor(me, place.area) : [];
  return (
    <>
      {tabs.length > 1 && (
        <nav className="area-tabs" aria-label={t(place!.area.label)}>
          {tabs.map((tab) => (
            <NavLink key={tab.to} to={tab.to} className={tab === place!.tab ? 'on' : undefined} aria-current={tab === place!.tab ? 'page' : undefined}>
              {t(tab.label)}
            </NavLink>
          ))}
        </nav>
      )}
      <Outlet />
    </>
  );
}

export function Shell() {
  const me = useMe();

  if (me.isPending) return <Loading />;
  if (me.isError) {
    return (
      <div className="signin">
        <ErrorNotice error={me.error} title={t('Couldn’t reach SATMAKON')} />
      </div>
    );
  }
  if (!me.data) return <SignIn />;

  const p = me.data;
  if (p.role === 'examiner') return <TopShell me={p} />;
  return <SideShell p={p} />;
}

function SideShell({ p }: { p: Profile }) {
  const { pathname } = useLocation();
  const [moreOpen, setMoreOpen] = useState(() => localStorage.getItem(MORE_KEY) === '1');
  // The texts waiting for a person (spec 45.2), for those who may decide.
  const texts = useArenaModeration(p.rights.includes('arena')).data?.waiting ?? 0;
  const waiting = (a: Area) => (a.id === 'arena' ? texts : 0);

  const { main, more } = layoutFor(p);
  const here = placeOf(pathname)?.area.id;
  // A page under More shows its row even while More is folded.
  const showMore = moreOpen || more.some((a) => a.id === here);
  const toggleMore = () => {
    localStorage.setItem(MORE_KEY, showMore ? '0' : '1');
    setMoreOpen(!showMore);
  };

  return (
    <div className="shell">
      <aside className="sidebar">
        <Wordmark panel={t(LAYOUT[p.role].title)} />
        <nav className="nav" aria-label={t('Main')}>
          {main.map((a) => (
            <Item key={a.id} area={a} me={p} active={a.id === here} waiting={waiting(a)} />
          ))}
          {more.length > 0 && (
            <>
              <button type="button" className="nav-more" aria-expanded={showMore} onClick={toggleMore}>
                <span>{t('More')}</span>
                {!showMore && <Badge n={more.reduce((n, a) => n + waiting(a), 0)} />}
                <ChevronDown size={16} aria-hidden />
              </button>
              {showMore && more.map((a) => <Item key={a.id} area={a} me={p} active={a.id === here} waiting={waiting(a)} />)}
            </>
          )}
        </nav>
        <Foot me={p} />
      </aside>
      <main className="main">
        <Page me={p} />
      </main>
    </div>
  );
}

/** An examiner's frame: no sidebar, the exams' pages along the top, To do and Re-checks with how many wait. */
function TopShell({ me }: { me: Profile }) {
  const { pathname } = useLocation();
  const place = placeOf(pathname);
  const exams = layoutFor(me).main.flatMap((a) => tabsFor(me, a));
  const now = useNow();
  const { work } = useWork(now);
  const badge: Record<string, number> = work ? { '/exams/to-do': workCount(work), '/exams/rechecks': work.appeals.length } : {};
  return (
    <div className="topshell">
      <header className="topbar">
        <Wordmark panel={t(LAYOUT[me.role].title)} />
        <nav className="topbar-nav" aria-label={t('Main')}>
          {exams.map((tab) => (
            <Link key={tab.to} to={tab.to} className={place?.tab === tab ? 'active' : undefined} aria-current={place?.tab === tab ? 'page' : undefined}>
              {t(tab.label)}
              <Badge n={badge[tab.to] ?? 0} />
            </Link>
          ))}
        </nav>
        <Foot me={me} />
      </header>
      <main className="main">
        <TopPage me={me} />
      </main>
    </div>
  );
}

function TopPage({ me }: { me: Profile }): ReactNode {
  const { pathname } = useLocation();
  const place = placeOf(pathname);
  if (place && !me.rights.includes(place.tab.right)) return <Navigate to={homeOf(me)} replace />;
  return <Outlet />;
}

/** The first page: the first of the person's sidebar. */
export function Home() {
  const me = useMe().data;
  return me ? <Navigate to={homeOf(me)} replace /> : null;
}
