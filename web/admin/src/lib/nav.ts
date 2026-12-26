import {
  Activity,
  BarChart3,
  BookOpenCheck,
  CalendarCheck,
  ClipboardCheck,
  Flag,
  Hourglass,
  IdCard,
  LifeBuoy,
  NotebookPen,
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
import { andList, msg, t } from '../i18n';

// The panel's layout (spec 13.1). The API decides what each role may see and
// do (`rights` in the profile) and refuses the rest; this file only lays the
// pages out: areas in the sidebar, an area's other pages as tabs at the top
// of its pages, and per role which areas come first and which wait under
// More.

/** A page of an area. `also`: addresses under it that aren't under `to`. */
export type Tab = { to: string; label: string; right: Right; also?: string[] };

export type AreaId =
  | 'school'
  | 'employees'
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
  | 'courses'
  | 'homework'
  | 'access';

export type Area = { id: AreaId; label: string; icon: LucideIcon; tabs: Tab[] };

export const AREAS: Area[] = [
  {
    id: 'school',
    label: msg('School overview'),
    icon: School,
    tabs: [
      { to: '/school', label: msg('Overview'), right: 'school' },
      { to: '/school/branches', label: msg('Branches'), right: 'school' },
    ],
  },
  { id: 'employees', label: msg('Employees'), icon: IdCard, tabs: [{ to: '/employees', label: msg('Employees'), right: 'staff' }] },
  {
    id: 'results',
    label: msg('SAT results'),
    icon: BarChart3,
    tabs: [
      { to: '/results', label: msg('Statistics'), right: 'results' },
      { to: '/results/bonuses', label: msg('Bonuses'), right: 'results' },
      { to: '/results/certificates', label: msg('Certificates'), right: 'results' },
      { to: '/results/settings', label: msg('Settings'), right: 'results_settings' },
    ],
  },
  { id: 'activity', label: msg('Who uses it'), icon: Activity, tabs: [{ to: '/activity', label: msg('Who uses it'), right: 'activity' }] },
  {
    id: 'attendance',
    label: msg('Attendance'),
    icon: CalendarCheck,
    tabs: [
      { to: '/lessons', label: msg('Lessons'), right: 'attendance', also: ['/sessions'] },
      { to: '/placement', label: msg('Level Check contacts'), right: 'attendance' },
      { to: '/corrections', label: msg('Teacher corrections'), right: 'attendance' },
    ],
  },
  {
    id: 'hollihop',
    label: msg('HolliHop'),
    icon: RefreshCw,
    tabs: [
      { to: '/writes', label: msg('Writes'), right: 'hollihop' },
      { to: '/issues', label: msg('Issues'), right: 'hollihop', also: ['/data-quality'] },
    ],
  },
  {
    id: 'rating',
    label: msg('Rating'),
    icon: ReceiptText,
    tabs: [
      { to: '/rating/missed', label: msg('Missed ratings'), right: 'rating', also: ['/rating'] },
      { to: '/rating/weeks', label: msg('Weekly ratings'), right: 'rating' },
      { to: '/rating/calendars', label: msg('Lesson calendars'), right: 'rating' },
      { to: '/rating/settings', label: msg('Rules'), right: 'rating' },
    ],
  },
  {
    id: 'exams',
    label: msg('Exams'),
    icon: ClipboardCheck,
    tabs: [
      { to: '/exams/to-do', label: msg('To do'), right: 'exams' },
      { to: '/exams', label: msg('Exams'), right: 'exams' },
      { to: '/exams/rechecks', label: msg('Re-checks'), right: 'exams' },
      { to: '/exams/tests', label: msg('Tests'), right: 'exams' },
      { to: '/grades', label: msg('Grades'), right: 'exams' },
      { to: '/term-grades', label: msg('Entered by hand'), right: 'exams' },
    ],
  },
  {
    id: 'support',
    label: msg('Support'),
    icon: LifeBuoy,
    tabs: [
      { to: '/support/teachers', label: msg('Teachers'), right: 'support', also: ['/support'] },
      { to: '/support/lessons', label: msg('Lessons'), right: 'support_lessons' },
      { to: '/support/topics', label: msg('Topics'), right: 'support_topics' },
      { to: '/support/checks', label: msg('Homework checks'), right: 'support' },
      { to: '/support/alerts', label: msg('Parent alerts'), right: 'support' },
      { to: '/support/clashes', label: msg('Clashes'), right: 'support' },
    ],
  },
  { id: 'parents', label: msg('Parents'), icon: Users, tabs: [{ to: '/parents', label: msg('Parents'), right: 'parents' }] },
  {
    id: 'practice',
    label: msg('Practice tests'),
    icon: BookOpenCheck,
    tabs: [
      { to: '/practice', label: msg('Tests'), right: 'practice' },
      { to: '/practice/queue', label: msg('Questions to fix'), right: 'practice' },
    ],
  },
  { id: 'competitions', label: msg('Competitions'), icon: Trophy, tabs: [{ to: '/competitions', label: msg('Competitions'), right: 'practice' }] },
  { id: 'reports', label: msg('Issue reports'), icon: Flag, tabs: [
      { to: '/reports', label: msg('Questions'), right: 'reports' },
      { to: '/reports/mako', label: msg('Mako’s answers'), right: 'reports' },
    ] },
  { id: 'arena', label: msg('Arena moderation'), icon: ShieldAlert, tabs: [{ to: '/arena', label: msg('Arena moderation'), right: 'arena' }] },
  {
    id: 'courses',
    label: msg('Courses'),
    icon: Hourglass,
    tabs: [
      { to: '/courses', label: msg('Delays'), right: 'courses', also: ['/courses/groups'] },
      { to: '/courses/reviews', label: msg('Reviews'), right: 'course_reviews' },
    ],
  },
  {
    id: 'homework',
    label: msg('Homework'),
    icon: NotebookPen,
    tabs: [
      { to: '/homework', label: msg('Groups without homework'), right: 'homework' },
      { to: '/homework/imports', label: msg('Imports'), right: 'homework_costs' },
    ],
  },
  { id: 'access', label: msg('Admins'), icon: ShieldCheck, tabs: [{ to: '/access', label: msg('Admins'), right: 'access' }] },
];

const ALL = AREAS.map((a) => a.id);

/** What a role's panel is called, and its areas: first the sidebar's, then under More. */
export const LAYOUT: Record<Role, { title: string; main: AreaId[]; more: AreaId[] }> = {
  ceo: {
    title: msg('CEO panel'),
    main: ['school', 'employees', 'results', 'activity', 'access'],
    more: ['courses', 'homework', 'attendance', 'hollihop', 'rating', 'exams', 'support', 'parents', 'practice', 'competitions', 'reports', 'arena'],
  },
  it: { title: msg('IT panel'), main: ALL, more: [] },
  manager: {
    title: msg('Manager panel'),
    main: ['school', 'employees', 'results', 'activity', 'attendance', 'hollihop', 'rating', 'support', 'courses', 'homework', 'access'],
    more: ['parents', 'practice', 'competitions', 'reports'],
  },
  admin: { title: msg('Admin panel'), main: ['attendance', 'hollihop', 'support', 'parents', 'courses', 'homework'], more: [] },
  methodist: { title: msg('Methodist panel'), main: ['practice', 'competitions', 'reports', 'support', 'courses'], more: [] },
  examiner: { title: msg('Exams'), main: ['exams'], more: [] },
};

/** The roles as people read them. */
export const ROLE_NAME: Record<Role, string> = {
  ceo: msg('CEO'),
  it: msg('IT moderator'),
  manager: msg('Manager'),
  admin: msg('Admin'),
  methodist: msg('Methodist'),
  examiner: msg('Examiner'),
};

/** What each role is for, as the Admins page explains it. */
export const ROLE_ABOUT: Record<Role, string> = {
  ceo: msg('Everything. Opens on the school overview; the rest waits under More.'),
  it: msg('Everything, all of it open in the sidebar, and the Arena’s moderation.'),
  manager: msg('Runs the school: the figures, the employees, attendance, HolliHop, the rating, support, the courses’ delays and their review, homework, and the admins. No exams, no Arena.'),
  admin: msg('Attendance, HolliHop, support, parents, the courses’ delays and homework of their branches only.'),
  methodist: msg('Practice tests, competitions, issue reports, support teachers and topics, and the review of large lesson changes.'),
  examiner: msg('Monthly, mid-term and final exams: sets them, types and checks the papers, publishes, answers re-checks, keeps the grade rules. Nothing else.'),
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

/** Who they are in the panel: "Admin, NOVZA and MINOR", "CEO, all branches". */
export function scopeLine(me: Profile): string {
  return `${t(ROLE_NAME[me.role])}, ${me.all_branches ? t('all branches') : andList(me.offices.map((o) => o.name))}`;
}
