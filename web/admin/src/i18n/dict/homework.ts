import type { Dict } from '../types';

// Teachers' homework (src/homework): the groups without any, the reminder,
// what reading PDFs costs.

export const ru: Dict = {
  // Groups (GroupsPage).
  'Groups without homework': 'Группы без домашнего задания',
  'Groups with a lesson in the last two weeks after which no homework was given. A teacher may have given it another way: ask first. One-to-one lessons and trial groups aren’t here.':
    'Группы, в которых за последние две недели был урок без домашнего задания. Возможно, преподаватель дал его по-другому: сначала спросите. Индивидуальных и пробных уроков здесь нет.',
  'Show every group': 'Показать все группы',
  'No group had a lesson in the last two weeks.': 'За последние две недели ни у одной группы не было урока.',
  'Every group had homework after each lesson.': 'У всех групп было домашнее задание после каждого урока.',
  'Lessons and their homework': 'Уроки и домашнее задание',
  Reminder: 'Напоминание',
  'Remind the teachers of {group}': 'Напоминать преподавателям группы {group}',
  'The reminders are off for every group now': 'Сейчас напоминания выключены для всех групп',
  'Given|homework': 'задано',
  'Course|homework': 'из курса',
  'Paper|homework': 'на бумаге',
  'None this time|homework': 'в этот раз нет',
  'Today|homework': 'сегодня',
  'No homework': 'не задано',
  'Homework was given, or one was still to hand in': 'Задание дали или ещё не прошёл срок прежнего',
  'The course’s own homework of the lesson': 'Домашнее задание урока из курса',
  'The teacher said it was given on paper': 'Преподаватель отметил, что дал задание на бумаге',
  'The teacher said there is none this time': 'Преподаватель отметил, что в этот раз задания нет',
  'The lesson was today: there is still time': 'Урок был сегодня: время ещё есть',
  'Nothing was given that we know of': 'Насколько мы знаем, ничего не задали',
  'Remind teachers to give homework': 'Напоминать преподавателям о домашнем задании',
  'A kind message in the app one hour after a lesson with no homework (at the latest at 21:00), and once more the next day at 12:00. The teacher can answer “Given on paper” or “No homework this time” with one tap, or switch these messages off for themselves.':
    'Доброжелательное сообщение в приложении через час после урока без домашнего задания (не позже 21:00) и ещё раз на следующий день в 12:00. Преподаватель может одним нажатием ответить «Задал на бумаге» или «В этот раз без задания» либо отключить эти сообщения у себя.',
  'Off for every group now. Switch it on once teachers have the new version of the app.':
    'Сейчас выключено для всех групп. Включите, когда у преподавателей будет новая версия приложения.',

  // Imports (ImportsPage).
  'Homework from PDFs': 'Домашние задания из PDF',
  'Teachers upload a PDF; an AI reads and solves its questions, the teacher checks what is unsure and gives them to their groups. Reading costs money, so it has limits.':
    'Преподаватель загружает PDF; ИИ считывает и решает вопросы, преподаватель проверяет сомнительные и даёт их группам. Считывание стоит денег, поэтому есть ограничения.',
  'Largest file': 'Наибольший файл',
  'A scan with photos is large; a PDF made on a computer rarely is.': 'Скан с фотографиями большой, а PDF, сделанный на компьютере, обычно маленький.',
  MB: 'МБ',
  'Pages in one file': 'Страниц в одном файле',
  'A homework has a few pages. A higher limit lets whole books in.': 'В домашнем задании несколько страниц. С большим лимитом пройдут и целые книги.',
  pages: 'страниц',
  'Imports a teacher a day': 'Импортов в день на преподавателя',
  'Saved homework given again doesn’t count.': 'Повторно заданные сохранённые задания не считаются.',
  imports: 'импортов',
  'Money a month, all teachers together': 'Денег в месяц на всех преподавателей вместе',
  'A file that would go over it isn’t read until the next month. Saved homework can still be given.':
    'Файл, который превысит эту сумму, не будет считан до следующего месяца. Сохранённые задания можно давать и дальше.',
  'This server can’t read PDFs yet: it needs the key and the storage in its settings.':
    'Этот сервер пока не может считывать PDF: в его настройках нужны ключ и хранилище.',
  'Teachers can import': 'Преподаватели могут импортировать',
  'This month: {used} of {all} for {n} import, {left} left.': {
    one: 'В этом месяце: {used} из {all} за {n} импорт, осталось {left}.',
    few: 'В этом месяце: {used} из {all} за {n} импорта, осталось {left}.',
    many: 'В этом месяце: {used} из {all} за {n} импортов, осталось {left}.',
    other: 'В этом месяце: {used} из {all} за {n} импорта, осталось {left}.',
  },
  dollars: 'долларов',
  'Cost|homework': 'Стоимость',
  'Nobody has imported a PDF yet.': 'Пока никто не импортировал PDF.',
  Imports: 'Импорты',
  'Not read': 'Не прочитано',
  Pages: 'Страницы',
  'Tokens read': 'Токенов прочитано',
  'Tokens written': 'Токенов написано',
};

export const uz: Dict = {
  // Groups (GroupsPage).
  'Groups without homework': 'Uy vazifasi berilmagan guruhlar',
  'Groups with a lesson in the last two weeks after which no homework was given. A teacher may have given it another way: ask first. One-to-one lessons and trial groups aren’t here.':
    'Soʻnggi ikki haftada darsidan keyin uy vazifasi berilmagan guruhlar. Oʻqituvchi uni boshqa yoʻl bilan bergan boʻlishi mumkin: avval soʻrang. Yakka darslar va sinov guruhlari bu yerda yoʻq.',
  'Show every group': 'Barcha guruhlarni koʻrsatish',
  'No group had a lesson in the last two weeks.': 'Soʻnggi ikki haftada hech bir guruhda dars boʻlmagan.',
  'Every group had homework after each lesson.': 'Barcha guruhlarga har bir darsdan keyin uy vazifasi berilgan.',
  'Lessons and their homework': 'Darslar va uy vazifasi',
  Reminder: 'Eslatma',
  'Remind the teachers of {group}': '{group} guruhi oʻqituvchilariga eslatish',
  'The reminders are off for every group now': 'Hozir eslatmalar barcha guruhlar uchun oʻchirilgan',
  'Given|homework': 'berilgan',
  'Course|homework': 'kursdan',
  'Paper|homework': 'qogʻozda',
  'None this time|homework': 'bu safar yoʻq',
  'Today|homework': 'bugun',
  'No homework': 'berilmagan',
  'Homework was given, or one was still to hand in': 'Vazifa berilgan yoki avvalgisining muddati hali tugamagan',
  'The course’s own homework of the lesson': 'Darsning kursdagi uy vazifasi',
  'The teacher said it was given on paper': 'Oʻqituvchi vazifani qogʻozda berganini belgilagan',
  'The teacher said there is none this time': 'Oʻqituvchi bu safar vazifa yoʻqligini belgilagan',
  'The lesson was today: there is still time': 'Dars bugun boʻldi: hali vaqt bor',
  'Nothing was given that we know of': 'Bizga maʼlum boʻlishicha, hech narsa berilmagan',
  'Remind teachers to give homework': 'Oʻqituvchilarga uy vazifasi haqida eslatish',
  'A kind message in the app one hour after a lesson with no homework (at the latest at 21:00), and once more the next day at 12:00. The teacher can answer “Given on paper” or “No homework this time” with one tap, or switch these messages off for themselves.':
    'Uy vazifasi berilmagan darsdan bir soat keyin (21:00 dan kechikmay) va yana bir marta ertasi kuni 12:00 da ilovada muloyim xabar. Oʻqituvchi bir bosishda «Qogʻozda berdim» yoki «Bu safar vazifasiz» deb javob berishi yoki bu xabarlarni oʻzida oʻchirib qoʻyishi mumkin.',
  'Off for every group now. Switch it on once teachers have the new version of the app.':
    'Hozir barcha guruhlar uchun oʻchirilgan. Oʻqituvchilarda ilovaning yangi versiyasi boʻlganda yoqing.',

  // Imports (ImportsPage).
  'Homework from PDFs': 'PDF dan uy vazifalari',
  'Teachers upload a PDF; an AI reads and solves its questions, the teacher checks what is unsure and gives them to their groups. Reading costs money, so it has limits.':
    'Oʻqituvchi PDF yuklaydi; sunʼiy intellekt savollarni oʻqiydi va yechadi, oʻqituvchi shubhalilarini tekshirib, guruhlariga beradi. Oʻqish pul turadi, shuning uchun cheklovlar bor.',
  'Largest file': 'Eng katta fayl',
  'A scan with photos is large; a PDF made on a computer rarely is.': 'Suratli skan katta boʻladi, kompyuterda tayyorlangan PDF esa odatda kichik.',
  MB: 'MB',
  'Pages in one file': 'Bitta fayldagi sahifalar',
  'A homework has a few pages. A higher limit lets whole books in.': 'Uy vazifasi bir necha sahifa boʻladi. Cheklov katta boʻlsa, butun kitoblar ham oʻtadi.',
  pages: 'sahifa',
  'Imports a teacher a day': 'Bir oʻqituvchiga kuniga import',
  'Saved homework given again doesn’t count.': 'Saqlangan vazifani qayta berish hisoblanmaydi.',
  imports: 'import',
  'Money a month, all teachers together': 'Barcha oʻqituvchilarga oyiga pul',
  'A file that would go over it isn’t read until the next month. Saved homework can still be given.':
    'Bu summadan oshadigan fayl keyingi oygacha oʻqilmaydi. Saqlangan vazifalarni berish mumkin.',
  'This server can’t read PDFs yet: it needs the key and the storage in its settings.':
    'Bu server hali PDF oʻqiy olmaydi: sozlamalarida kalit va xotira kerak.',
  'Teachers can import': 'Oʻqituvchilar import qila oladi',
  'This month: {used} of {all} for {n} import, {left} left.': 'Bu oy {n} ta import uchun {all} dan {used} sarflandi, {left} qoldi.',
  dollars: 'dollar',
  'Cost|homework': 'Narxi',
  'Nobody has imported a PDF yet.': 'Hali hech kim PDF import qilmagan.',
  Imports: 'Importlar',
  'Not read': 'Oʻqilmagan',
  Pages: 'Sahifalar',
  'Tokens read': 'Oʻqilgan tokenlar',
  'Tokens written': 'Yozilgan tokenlar',
};
