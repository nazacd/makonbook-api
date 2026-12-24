import type { Dict } from '../types';

// The courses' flows and delays (src/courses).

export const ru: Dict = {
  // The delays (DelaysPage).
  'Course delays': 'Отставания по курсам',
  'Where each group is in its course. Every extra stop a teacher adds is one lesson of delay; the expected end lays what is left on the group’s lesson days from today.':
    'Где каждая группа находится в своём курсе. Каждая дополнительная остановка, которую добавляет преподаватель, это один урок отставания; ожидаемое окончание раскладывает оставшееся по дням уроков группы начиная с сегодня.',
  'Every course': 'Все курсы',
  'No group studies a new course in these branches yet.': 'В этих филиалах пока ни одна группа не занимается по новому курсу.',
  'With extra stops': 'С доп. остановками',
  'Expected to end late': 'Закончат позже плана',
  'Now at': 'Сейчас',
  'Lessons done': 'Пройдено уроков',
  'Extra stops': 'Доп. остановки',
  Started: 'Начало',
  'Planned end': 'Окончание по плану',
  'Expected end': 'Ожидаемое окончание',
  Delay: 'Отставание',
  'Not started|course': 'Не начат',
  'Not started|flow': 'Не начат',
  'Learning|flow': 'Проходят',
  'Done|flow': 'Пройден',
  'On plan': 'По плану',
  '{n} day early': { one: 'На {n} день раньше', few: 'На {n} дня раньше', many: 'На {n} дней раньше', other: 'На {n} дня раньше' },
  '{n} day late': { one: 'На {n} день позже', few: 'На {n} дня позже', many: 'На {n} дней позже', other: 'На {n} дня позже' },

  // A group (GroupPage).
  'The flow began from the old count at lesson {n}; the lessons before it are marked done by migration.':
    'Прохождение началось со старого подсчёта на уроке {n}; уроки до него отмечены пройденными при переносе.',
  Places: 'Этапы',
  'Place|flow': 'Этап',
  State: 'Состояние',
  'From the old count': 'Из старого подсчёта',
  'No extra stops: the group is on plan.': 'Дополнительных остановок нет: группа идёт по плану.',
  Review: 'Разбор ошибок',
  'Fresh set': 'Новые задания',
  'Level check': 'Проверка уровня',
  'Lesson {n}: {title}': 'Урок {n}: {title}',
  Undone: 'Отменено',
  'What the teachers did': 'Действия преподавателей',
  '{n} action': { one: '{n} действие', few: '{n} действия', many: '{n} действий', other: '{n} действия' },
  'Nothing yet: no lesson has started.': 'Пока ничего: ни один урок не начат.',
  What: 'Что',
  'Started learning': 'Начал урок',
  'Confirmed done': 'Подтвердил прохождение',
  'Added an extra stop': 'Добавил доп. остановку',
  Undid: 'Отменил',
  'Undone on {when}': 'Отменено {when}',
};

export const uz: Dict = {
  // The delays (DelaysPage).
  'Course delays': 'Kurslardagi kechikishlar',
  'Where each group is in its course. Every extra stop a teacher adds is one lesson of delay; the expected end lays what is left on the group’s lesson days from today.':
    'Har bir guruh oʻz kursining qayerida. Oʻqituvchi qoʻshgan har bir qoʻshimcha bekat bir dars kechikish; kutilayotgan tugash qolganini bugundan boshlab guruhning dars kunlariga joylaydi.',
  'Every course': 'Barcha kurslar',
  'No group studies a new course in these branches yet.': 'Bu filiallarda hali hech bir guruh yangi kurs boʻyicha oʻqimayapti.',
  'With extra stops': 'Qoʻshimcha bekatli',
  'Expected to end late': 'Rejadan kech tugaydi',
  'Now at': 'Hozir',
  'Lessons done': 'Oʻtilgan darslar',
  'Extra stops': 'Qoʻshimcha bekatlar',
  Started: 'Boshlangan',
  'Planned end': 'Reja boʻyicha tugash',
  'Expected end': 'Kutilayotgan tugash',
  Delay: 'Kechikish',
  'Not started|course': 'Boshlanmagan',
  'Not started|flow': 'Boshlanmagan',
  'Learning|flow': 'Oʻtilmoqda',
  'Done|flow': 'Oʻtildi',
  'On plan': 'Reja boʻyicha',
  '{n} day early': '{n} kun erta',
  '{n} day late': '{n} kun kech',

  // A group (GroupPage).
  'The flow began from the old count at lesson {n}; the lessons before it are marked done by migration.':
    'Oʻtish eski hisobdan {n}-darsda boshlandi; undan oldingi darslar koʻchirishda oʻtilgan deb belgilangan.',
  Places: 'Bosqichlar',
  'Place|flow': 'Bosqich',
  State: 'Holat',
  'From the old count': 'Eski hisobdan',
  'No extra stops: the group is on plan.': 'Qoʻshimcha bekatlar yoʻq: guruh reja boʻyicha.',
  Review: 'Xatolar tahlili',
  'Fresh set': 'Yangi topshiriqlar',
  'Level check': 'Daraja tekshiruvi',
  'Lesson {n}: {title}': '{n}-dars: {title}',
  Undone: 'Bekor qilingan',
  'What the teachers did': 'Oʻqituvchilarning amallari',
  '{n} action': '{n} ta amal',
  'Nothing yet: no lesson has started.': 'Hozircha hech narsa: birorta dars boshlanmagan.',
  What: 'Nima',
  'Started learning': 'Darsni boshladi',
  'Confirmed done': 'Oʻtilganini tasdiqladi',
  'Added an extra stop': 'Qoʻshimcha bekat qoʻshdi',
  Undid: 'Bekor qildi',
  'Undone on {when}': 'Bekor qilingan: {when}',
};
