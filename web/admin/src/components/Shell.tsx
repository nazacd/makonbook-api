import { ChevronDown, LogOut, Moon, Sun, type LucideIcon } from 'lucide-react';
import { useState, type ReactNode } from 'react';
import { Link, Navigate, NavLink, Outlet, useLocation } from 'react-router';

import { useMe, useSignOut, type Profile } from '../api/hooks';
import { homeOf, LAYOUT, layoutFor, placeOf, scopeLine, tabsFor, type Area } from '../lib/nav';
import { useNow } from '../lib/now';
import { useTheme } from '../lib/theme';
import { useWork, workCount } from '../exams/common';
import { SignIn } from '../pages/SignIn';
import { Wordmark } from './brand/Logo';
import { ErrorNotice, Loading, Notice } from './ui';

// Signed out, every address shows the sign-in form; signed in, the panel of
// the person's role (lib/nav.ts): a floating sidebar of areas, the rarely
// used ones folded under More, beside the page, whose area's other pages are
// tabs above it. An examiner has no sidebar: a bar along the top, opening
// on To do.

const MORE_KEY = 'mb.admin.more';

function Item({ area, me, active }: { area: Area; me: Profile; active: boolean }) {
  const I: LucideIcon = area.icon;
  return (
    <Link to={tabsFor(me, area)[0]?.to ?? '/'} className={active ? 'active' : undefined} aria-current={active ? 'page' : undefined}>
      <I size={18} strokeWidth={1.9} aria-hidden />
      <span>{area.label}</span>
    </Link>
  );
}

function initials(name: string) {
  return name
    .split(/\s+/)
    .map((w) => w[0])
    .join('')
    .slice(0, 2)
    .toUpperCase();
}

function Foot({ me }: { me: Profile }) {
  const signOut = useSignOut();
  const { dark, toggle } = useTheme();
  return (
    <div className="sidebar-foot">
      <div className="who">
        <span className="who-avatar" aria-hidden>
          {initials(me.name)}
        </span>
        <div className="who-text">
          <div>{me.name}</div>
          <div className="small faint">{scopeLine(me)}</div>
        </div>
      </div>
      <div className="foot-row">
        <button className="icon-btn" onClick={toggle} aria-label={dark ? 'Light mode' : 'Dark mode'} title={dark ? 'Light mode' : 'Dark mode'}>
          {dark ? <Sun size={17} /> : <Moon size={17} />}
        </button>
        <button className="btn secondary small" style={{ flex: 1 }} onClick={() => signOut.mutate()} disabled={signOut.isPending}>
          <LogOut size={15} aria-hidden /> Sign out
        </button>
      </div>
    </div>
  );
}

/** The page, or a notice when its area isn't the person's; tabs above it when the area has several. */
function Page({ me }: { me: Profile }) {
  const { pathname } = useLocation();
  const place = placeOf(pathname);
  if (place && !me.rights.includes(place.tab.right)) {
    return (
      <Notice tone="warning" title="Not in your panel">
        Your role doesn’t open this page. <Link to={homeOf(me)}>Back to your first page</Link>
      </Notice>
    );
  }
  const tabs = place ? tabsFor(me, place.area) : [];
  return (
    <>
      {tabs.length > 1 && (
        <nav className="area-tabs" aria-label={place!.area.label}>
          {tabs.map((t) => (
            <NavLink key={t.to} to={t.to} className={t === place!.tab ? 'on' : undefined} aria-current={t === place!.tab ? 'page' : undefined}>
              {t.label}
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
  const { pathname } = useLocation();
  const [moreOpen, setMoreOpen] = useState(() => localStorage.getItem(MORE_KEY) === '1');

  if (me.isPending) return <Loading />;
  if (me.isError) {
    return (
      <div className="signin">
        <ErrorNotice error={me.error} title="Couldn’t reach SATMAKON" />
      </div>
    );
  }
  if (!me.data) return <SignIn />;

  const p = me.data;
  if (p.role === 'examiner') return <TopShell me={p} />;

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
        <Wordmark panel={LAYOUT[p.role].title} />
        <nav className="nav" aria-label="Main">
          {main.map((a) => (
            <Item key={a.id} area={a} me={p} active={a.id === here} />
          ))}
          {more.length > 0 && (
            <>
              <button type="button" className="nav-more" aria-expanded={showMore} onClick={toggleMore}>
                <span>More</span>
                <ChevronDown size={16} aria-hidden />
              </button>
              {showMore && more.map((a) => <Item key={a.id} area={a} me={p} active={a.id === here} />)}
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
        <Wordmark panel={LAYOUT[me.role].title} />
        <nav className="topbar-nav" aria-label="Main">
          {exams.map((t) => (
            <Link key={t.to} to={t.to} className={place?.tab === t ? 'active' : undefined} aria-current={place?.tab === t ? 'page' : undefined}>
              {t.label}
              {(badge[t.to] ?? 0) > 0 && (
                <span className="nav-badge" aria-label={`, ${badge[t.to]} waiting`}>
                  {badge[t.to]}
                </span>
              )}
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
