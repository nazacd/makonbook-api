import {
  Activity,
  BarChart3,
  BookOpenCheck,
  CalendarCheck,
  ClipboardCheck,
  Flag,
  LifeBuoy,
  ReceiptText,
  RefreshCw,
  School,
  ShieldAlert,
  ShieldCheck,
  Trophy,
  Users,
  type LucideIcon,
} from 'lucide-react';

import type { Profile, Right, Role } from '../api/hooks';

// The panel's layout (spec 13.1). The API decides what each role may see and
// do (`rights` in the profile) and refuses the rest; this file only lays the
// pages out: areas in the sidebar, an area's other pages as tabs at the top
// of its pages, and per role which areas come first and which wait under
// More.

/** A page of an area. `also`: addresses under it that aren't under `to`. */
export type Tab = { to: string; label: string; right: Right; also?: string[] };

export type AreaId =
  | 'school'
  | 'results'
  | 'activity'
  | 'attendance'
  | 'hollihop'
  | 'rating'
  | 'exams'
  | 'support'
  | 'parents'
  | 'practice'
  | 'competitions'
  | 'reports'
  | 'arena'
  | 'access';

export type Area = { id: AreaId; label: string; icon: LucideIcon; tabs: Tab[] };

export const AREAS: Area[] = [
  {
    id: 'school',
    label: 'School overview',
    icon: School,
    tabs: [
      { to: '/school', label: 'Overview', right: 'school' },
      { to: '/school/branches', label: 'Branches', right: 'school' },
    ],
  },
  {
    id: 'results',
    label: 'SAT results',
    icon: BarChart3,
    tabs: [
      { to: '/results', label: 'Statistics', right: 'results' },
      { to: '/results/bonuses', label: 'Bonuses', right: 'results' },
      { to: '/results/certificates', label: 'Certificates', right: 'results' },
      { to: '/results/settings', label: 'Settings', right: 'results_settings' },
    ],
  },
  { id: 'activity', label: 'Who uses it', icon: Activity, tabs: [{ to: '/activity', label: 'Who uses it', right: 'activity' }] },
  {
    id: 'attendance',
    label: 'Attendance',
    icon: CalendarCheck,
    tabs: [
      { to: '/lessons', label: 'Lessons', right: 'attendance', also: ['/sessions'] },
      { to: '/corrections', label: 'Teacher corrections', right: 'attendance' },
    ],
  },
  {
    id: 'hollihop',
    label: 'HolliHop',
    icon: RefreshCw,
    tabs: [
      { to: '/writes', label: 'Writes', right: 'hollihop' },
      { to: '/issues', label: 'Issues', right: 'hollihop', also: ['/data-quality'] },
    ],
  },
  {
    id: 'rating',
    label: 'Rating',
    icon: ReceiptText,
    tabs: [
      { to: '/rating/missed', label: 'Missed ratings', right: 'rating', also: ['/rating'] },
      { to: '/rating/calendars', label: 'Lesson calendars', right: 'rating' },
      { to: '/rating/settings', label: 'Rules', right: 'rating' },
    ],
  },
  {
    id: 'exams',
    label: 'Exams',
    icon: ClipboardCheck,
    tabs: [
      { to: '/exams/to-do', label: 'To do', right: 'exams' },
      { to: '/exams', label: 'Exams', right: 'exams' },
      { to: '/exams/rechecks', label: 'Re-checks', right: 'exams' },
      { to: '/exams/tests', label: 'Tests', right: 'exams' },
      { to: '/grades', label: 'Grades', right: 'exams' },
      { to: '/term-grades', label: 'Entered by hand', right: 'exams' },
    ],
  },
  {
    id: 'support',
    label: 'Support',
    icon: LifeBuoy,
    tabs: [
      { to: '/support/teachers', label: 'Teachers', right: 'support', also: ['/support'] },
      { to: '/support/lessons', label: 'Lessons', right: 'support_lessons' },
      { to: '/support/topics', label: 'Topics', right: 'support_topics' },
    ],
  },
  { id: 'parents', label: 'Parents', icon: Users, tabs: [{ to: '/parents', label: 'Parents', right: 'parents' }] },
  {
    id: 'practice',
    label: 'Practice tests',
    icon: BookOpenCheck,
    tabs: [
      { to: '/practice', label: 'Tests', right: 'practice' },
      { to: '/practice/queue', label: 'Questions to fix', right: 'practice' },
    ],
  },
  { id: 'competitions', label: 'Competitions', icon: Trophy, tabs: [{ to: '/competitions', label: 'Competitions', right: 'practice' }] },
  { id: 'reports', label: 'Issue reports', icon: Flag, tabs: [{ to: '/reports', label: 'Issue reports', right: 'reports' }] },
  { id: 'arena', label: 'Arena moderation', icon: ShieldAlert, tabs: [{ to: '/arena', label: 'Arena moderation', right: 'arena' }] },
  { id: 'access', label: 'Admins', icon: ShieldCheck, tabs: [{ to: '/access', label: 'Admins', right: 'access' }] },
];

const ALL = AREAS.map((a) => a.id);

/** What a role's panel is called, and its areas: first the sidebar's, then under More. */
export const LAYOUT: Record<Role, { title: string; main: AreaId[]; more: AreaId[] }> = {
  ceo: {
    title: 'CEO panel',
    main: ['school', 'results', 'activity', 'access'],
    more: ['attendance', 'hollihop', 'rating', 'exams', 'support', 'parents', 'practice', 'competitions', 'reports', 'arena'],
  },
  it: { title: 'IT panel', main: ALL, more: [] },
  manager: {
    title: 'Manager panel',
    main: ['school', 'results', 'activity', 'attendance', 'hollihop', 'rating', 'support', 'access'],
    more: ['parents', 'practice', 'competitions', 'reports'],
  },
  admin: { title: 'Admin panel', main: ['attendance', 'hollihop', 'support', 'parents'], more: [] },
  methodist: { title: 'Methodist panel', main: ['practice', 'competitions', 'reports', 'support'], more: [] },
  examiner: { title: 'Exams', main: ['exams'], more: [] },
};

/** The roles as people read them. */
export const ROLE_NAME: Record<Role, string> = {
  ceo: 'CEO',
  it: 'IT moderator',
  manager: 'Manager',
  admin: 'Admin',
  methodist: 'Methodist',
  examiner: 'Examiner',
};

/** What each role is for, as the Admins page explains it. */
export const ROLE_ABOUT: Record<Role, string> = {
  ceo: 'Everything. Opens on the school overview; the rest waits under More.',
  it: 'Everything, all of it open in the sidebar, and the Arena’s moderation.',
  manager: 'Runs the school: the figures, attendance, HolliHop, the rating, support and the admins. No exams, no Arena.',
  admin: 'Attendance, HolliHop, support and parents of their branches only.',
  methodist: 'Practice tests, competitions, issue reports, support teachers and topics.',
  examiner: 'Monthly, mid-term and final exams: sets them, types and checks the papers, publishes, answers re-checks, keeps the grade rules. Nothing else.',
};

export function can(me: Profile, right: Right): boolean {
  return me.rights.includes(right);
}

/** The tabs of an area the person may open. */
export function tabsFor(me: Profile, area: Area): Tab[] {
  return area.tabs.filter((t) => can(me, t.right));
}

/** The sidebar's areas and those under More, as the person may open them. */
export function layoutFor(me: Profile): { main: Area[]; more: Area[] } {
  const layout = LAYOUT[me.role];
  const open = (id: AreaId) => AREAS.find((a) => a.id === id && tabsFor(me, a).length > 0);
  const main = layout.main.map(open).filter((a): a is Area => !!a);
  const more = layout.more.map(open).filter((a): a is Area => !!a);
  // A right the layout forgot still reaches its pages.
  for (const a of AREAS) {
    if (!main.includes(a) && !more.includes(a) && tabsFor(me, a).length > 0) more.push(a);
  }
  return { main, more };
}

const under = (path: string, to: string) => path === to || path.startsWith(to + '/');

/** The area and tab an address belongs to (the longest match), if any. */
export function placeOf(path: string): { area: Area; tab: Tab } | null {
  let best: { area: Area; tab: Tab; len: number } | null = null;
  for (const area of AREAS) {
    for (const tab of area.tabs) {
      for (const to of [tab.to, ...(tab.also ?? [])]) {
        if (under(path, to) && (!best || to.length > best.len)) best = { area, tab, len: to.length };
      }
    }
  }
  return best && { area: best.area, tab: best.tab };
}

/** Where the person lands: the first page of their sidebar. */
export function homeOf(me: Profile): string {
  const first = layoutFor(me).main[0];
  return (first && tabsFor(me, first)[0]?.to) || '/';
}

/** "NOVZA, MINOR and CHILONZOR" */
export function andList(names: string[]): string {
  return names.length <= 1 ? names.join('') : `${names.slice(0, -1).join(', ')} and ${names[names.length - 1]}`;
}

/** Who they are in the panel: "Admin, NOVZA and MINOR", "CEO, all branches". */
export function scopeLine(me: Profile): string {
  return `${ROLE_NAME[me.role]}, ${me.all_branches ? 'all branches' : andList(me.offices.map((o) => o.name))}`;
}
