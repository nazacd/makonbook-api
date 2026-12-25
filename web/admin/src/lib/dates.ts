import { lang, type Lang } from '../i18n';

// Dates and times are shown in the school's time zone, wherever the admin is,
// and in the panel's language. The names are our own tables, not Intl's:
// browsers carry no Uzbek dates, and Russian needs its own shortenings.
export const SCHOOL_TZ = 'Asia/Tashkent';

const timeFmt = new Intl.DateTimeFormat('en-GB', { timeZone: SCHOOL_TZ, hour: '2-digit', minute: '2-digit', hour12: false });
const dayFmt = new Intl.DateTimeFormat('en-CA', { timeZone: SCHOOL_TZ, year: 'numeric', month: '2-digit', day: '2-digit' });

type Names = {
  /** A month in a date: "12 October", "12 октября", "12-oktabr". */
  month: string[];
  monthShort: string[];
  /** A month on its own: "October 2026", "октябрь 2026". */
  alone: string[];
  /** Sunday first. */
  weekday: string[];
  weekdayShort: string[];
};

const NAMES: Record<Lang, Names> = {
  en: {
    month: ['January', 'February', 'March', 'April', 'May', 'June', 'July', 'August', 'September', 'October', 'November', 'December'],
    monthShort: ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'],
    alone: ['January', 'February', 'March', 'April', 'May', 'June', 'July', 'August', 'September', 'October', 'November', 'December'],
    weekday: ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'],
    weekdayShort: ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat'],
  },
  ru: {
    month: ['января', 'февраля', 'марта', 'апреля', 'мая', 'июня', 'июля', 'августа', 'сентября', 'октября', 'ноября', 'декабря'],
    monthShort: ['янв', 'фев', 'мар', 'апр', 'мая', 'июн', 'июл', 'авг', 'сен', 'окт', 'ноя', 'дек'],
    alone: ['январь', 'февраль', 'март', 'апрель', 'май', 'июнь', 'июль', 'август', 'сентябрь', 'октябрь', 'ноябрь', 'декабрь'],
    weekday: ['воскресенье', 'понедельник', 'вторник', 'среда', 'четверг', 'пятница', 'суббота'],
    weekdayShort: ['вс', 'пн', 'вт', 'ср', 'чт', 'пт', 'сб'],
  },
  uz: {
    month: ['yanvar', 'fevral', 'mart', 'aprel', 'may', 'iyun', 'iyul', 'avgust', 'sentabr', 'oktabr', 'noyabr', 'dekabr'],
    monthShort: ['yan', 'fev', 'mar', 'apr', 'may', 'iyn', 'iyl', 'avg', 'sen', 'okt', 'noy', 'dek'],
    alone: ['yanvar', 'fevral', 'mart', 'aprel', 'may', 'iyun', 'iyul', 'avgust', 'sentabr', 'oktabr', 'noyabr', 'dekabr'],
    weekday: ['yakshanba', 'dushanba', 'seshanba', 'chorshanba', 'payshanba', 'juma', 'shanba'],
    weekdayShort: ['Yak', 'Dush', 'Sesh', 'Chor', 'Pay', 'Jum', 'Shan'],
  },
};

/** The first letter in capitals: a date that starts a sentence or stands as a heading ("Понедельник, 12 октября 2026"). */
export const cap = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

/** A calendar day: year, month 0–11, day, weekday 0–6 from Sunday. */
export type Day = { y: number; m: number; d: number; wd: number };

/** The day of a YYYY-MM-DD date. */
export function dayOf(date: string): Day {
  const [y = 0, m = 1, d = 1] = date.slice(0, 10).split('-').map(Number);
  return { y, m: m - 1, d, wd: new Date(Date.UTC(y, m - 1, d)).getUTCDay() };
}

/** The school's day of a moment. */
export function schoolDayOf(when: string | Date): Day {
  return dayOf(dayFmt.format(typeof when === 'string' ? new Date(when) : when));
}

export type DayStyle = { weekday?: 'short' | 'long'; month: 'short' | 'long'; year?: boolean };

/**
 * A day as the panel's language writes it: "Mon, 12 Oct 2026",
 * "понедельник, 12 октября 2026", "dushanba, 12-oktabr, 2026".
 */
export function formatDay(day: Day, style: DayStyle): string {
  const l = lang();
  const n = NAMES[l];
  const mon = (style.month === 'long' ? n.month : n.monthShort)[day.m];
  const wd = style.weekday ? (style.weekday === 'long' ? n.weekday : n.weekdayShort)[day.wd] + ', ' : '';
  if (l === 'uz') return `${wd}${day.d}-${mon}${style.year ? `, ${day.y}` : ''}`;
  return `${wd}${day.d} ${mon}${style.year ? ` ${day.y}` : ''}`;
}

/** "October 2026", "октябрь 2026", "oktabr 2026": a month on its own, from YYYY-MM or a date. */
export function monthYear(date: string): string {
  const { y, m } = dayOf(date.length === 7 ? `${date}-01` : date);
  return `${NAMES[lang()].alone[m]} ${y}`;
}

/** "Oct", "окт", "okt" for a date's month: a chart's axis. */
export function monthShort(date: string): string {
  return NAMES[lang()].monthShort[dayOf(date).m]!;
}

/** A month's name on its own, 0–11: "October", "октябрь". */
export function monthName(m: number): string {
  return NAMES[lang()].alone[m]!;
}

/** A weekday's name, 0–6 from Sunday: "Mon", "пн", "Dush"; "Monday", "понедельник", "dushanba". */
export function weekdayName(wd: number, style: 'short' | 'long' = 'short'): string {
  const n = NAMES[lang()];
  return (style === 'long' ? n.weekday : n.weekdayShort)[((wd % 7) + 7) % 7]!;
}

/** Today at the school, YYYY-MM-DD. */
export function schoolToday(now: Date = new Date()): string {
  return dayFmt.format(now);
}

/** YYYY-MM-DD plus n days. */
export function addDays(date: string, n: number): string {
  const d = new Date(`${date}T00:00:00Z`);
  d.setUTCDate(d.getUTCDate() + n);
  return d.toISOString().slice(0, 10);
}

/** "Monday, 12 October 2026" for a calendar date ("понедельник, …": cap() it to start a sentence). */
export function longDate(date: string): string {
  return formatDay(dayOf(date), { weekday: 'long', month: 'long', year: true });
}

/** "12 October 2026" for a calendar date, inside a sentence. */
export function plainDate(date: string): string {
  return formatDay(dayOf(date), { month: 'long', year: true });
}

/** "12 Oct 2026" for a calendar date. */
export function mediumDate(date: string): string {
  return formatDay(dayOf(date), { month: 'short', year: true });
}

/** "12 Oct" for a calendar date. */
export function shortDate(date: string): string {
  return formatDay(dayOf(date), { month: 'short' });
}

/** "12 October" for a calendar date. */
export function dayMonth(date: string): string {
  return formatDay(dayOf(date), { month: 'long' });
}

/** "4–10 January", "28 December – 3 January": a week by its Monday. */
export function weekRange(monday: string): string {
  const sunday = addDays(monday, 6);
  const a = dayOf(monday);
  return a.m === dayOf(sunday).m ? `${a.d}–${dayMonth(sunday)}` : `${dayMonth(monday)} – ${dayMonth(sunday)}`;
}

/** The Monday of a date's week. */
export function mondayOf(date: string): string {
  return addDays(date, -((dayOf(date).wd + 6) % 7));
}

/** "14:05", school time. */
export function clock(iso: string): string {
  return timeFmt.format(new Date(iso));
}

/** "Mon, 12 Oct 2026, 14:05", school time. */
export function dateTime(iso: string): string {
  return `${formatDay(schoolDayOf(iso), { weekday: 'short', month: 'short', year: true })}, ${clock(iso)}`;
}

export function isDate(s: string | null): s is string {
  return !!s && /^\d{4}-\d{2}-\d{2}$/.test(s) && !Number.isNaN(Date.parse(`${s}T00:00:00Z`));
}
