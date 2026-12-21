# The panel's languages

The admin panel speaks English, Russian and Uzbek (Latin). The code writes
English; that English is the key into each language's dictionary.

## Writing a phrase

```tsx
import { msg, t, tn, tx } from '../i18n';

<h1>{t('Certificates')}</h1>
<p>{t('Page {page} of {pages}', { page, pages })}</p>
<p>{tn(count, '{n} certificate', '{n} certificates')}</p>
<p>{tx('Sign in as {name}.', { name: <b>{who}</b> })}</p>
```

- `t(phrase, vars?)`: a phrase, with `{placeholders}` filled from `vars`.
  Never build a phrase from pieces (`t('Taught') + ' ' + t('them')`) or
  with `${…}`: word order differs between the languages. One sentence is
  one phrase.
- `tn(n, one, other, vars?)`: a counted phrase. `{n}` is the number as the
  language writes it. Russian gives `one`, `few`, `many` (and `other` for
  fractions); Uzbek one form (`{n} ta sertifikat`).
- `tx(phrase, nodes)`: a phrase with page elements in it (a link, bold).
- `msg(phrase)`: marks a phrase where it can't be translated yet, in a
  constant built when its file loads (`STATUS`, tabs). Translate it where it
  is shown: `t(STATUS[s].label)`. Never call `t()` at the top level of a
  file: the language can change after the file loads.
- The same English with two meanings gets a context after a bar, never
  shown: `t('Open|state')` and `t('Open|action')`.
- Dates: `lib/dates.ts` (`plainDate`, `longDate`, `mediumDate`, `shortDate`,
  `dayMonth`, `monthYear`, `monthShort`, `dateTime`, `clock`, `formatDay`).
  Russian and Uzbek weekdays and months are in small letters; `cap()` one
  that starts a sentence or stands as a heading. Numbers: `num()` from
  `i18n` (1,234.5 in English; 1 234,5 in Russian and Uzbek).
- `andList(names)` joins with "and", "и", "va".

The dictionaries are `dict/<area>.ts`, one per area, each with `ru` and `uz`.
A phrase two areas use goes in `common.ts`, once. Together they are a chunk
of their own, fetched only when the panel is in Russian or Uzbek (the panel
waits for it before its first page, and the switcher before switching).

`npm run lint` runs `scripts/i18n-check.mjs`: every phrase needs its Russian
and Uzbek with the same placeholders, no dictionary keeps an unused phrase,
and no text goes on the page without `t()`. `node scripts/i18n-check.mjs
src/results src/i18n/dict/results.ts` checks one area. A line that must stay
as it is (a code, a formula) carries `// i18n-ignore` on it or above it. In
development, `?lang=pseudo` shows every translated phrase as ⟦…⟧, so text
that skips `t()` stands out.

## What stays in English for now

What the API writes: its error messages, a credit's reasons (`why_not`,
`match_why`, `no_points`), Match again's results, Claude's reasons. Names
from HolliHop, branch and group names, and test content are never translated.

## House rules

- No " · " between words, nor an em dash or a bullet in its place: commas,
  plain words, or separate elements.
- Uzbek: oʻ and gʻ with ʻ (U+02BB), the apostrophe as ʼ (U+02BC): oʻquvchi,
  gʻolib, eʼlon. Quotation marks «…» in Russian and Uzbek.
- Short, plain words, as an admin would say them; the panel's tone is
  friendly and direct, never bureaucratic. Russian addresses the reader as
  «вы» (without a capital), Uzbek as «siz».
- Buttons are verbs: Сохранить, Saqlash.

## Glossary

| English | Russian | Uzbek |
| --- | --- | --- |
| teacher | преподаватель | oʻqituvchi |
| student | ученик | oʻquvchi |
| group | группа | guruh |
| branch | филиал | filial |
| region | регион | hudud |
| department (Online, Offline) | отдел | boʻlim |
| certificate | сертификат | sertifikat |
| score (an SAT score, 1450) | балл | ball |
| points (a teacher's points for a certificate) | очки | ochko |
| bonus | бонус | bonus |
| result | результат | natija |
| sitting (one SAT taken) | сдача | topshirish |
| counted | засчитан | hisoblangan |
| to check | на проверку | tekshirish uchun |
| set aside | отложен | chetga olingan |
| not ours | не наш | bizniki emas |
| Improvements | Улучшения | Oʻsish |
| Self-studies | Самоподготовка | Mustaqil tayyorgarlik |
| exam (monthly, mid-term, final) | экзамен (ежемесячный, промежуточный, итоговый) | imtihon (oylik, oraliq, yakuniy) |
| examiner | экзаменатор | imtihon oluvchi |
| paper (a student's exam paper) | работа | ish |
| re-check | перепроверка | qayta tekshiruv |
| grade | оценка | baho |
| test (a practice or exam test) | тест | test |
| question | вопрос | savol |
| answer | ответ | javob |
| lesson | урок | dars |
| attendance | посещаемость | davomat |
| rating (teachers rate students) | рейтинг, оценивание | reyting, baholash |
| support (extra help lessons) | поддержка | qoʻshimcha yordam |
| competition | соревнование | musobaqa |
| parent | родитель | ota-ona |
| admin | администратор | admin |
| R&W (SAT section) | R&W | R&W |
| Math | Математика | Matematika |
| English (a subject) | Английский | Ingliz tili |
| Online, Offline | Онлайн, Офлайн | Onlayn, Oflayn |
| soʻm | сум | soʻm |
