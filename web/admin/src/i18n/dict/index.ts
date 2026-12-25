import type { Dict } from '../types';
import * as common from './common';
import * as courses from './courses';
import * as exams from './exams';
import * as homework from './homework';
import * as pages from './pages';
import * as practice from './practice';
import * as results from './results';
import * as school from './school';
import * as staff from './staff';
import * as support from './support';

// One dictionary per area, so each can be filled on its own; a phrase two
// areas share lives in common.ts (the check refuses a phrase in two files).
const areas = [common, results, school, exams, pages, practice, support, courses, homework, staff];

export const DICT: Record<'ru' | 'uz', Dict> = {
  ru: Object.assign({}, ...areas.map((a) => a.ru)),
  uz: Object.assign({}, ...areas.map((a) => a.uz)),
};
