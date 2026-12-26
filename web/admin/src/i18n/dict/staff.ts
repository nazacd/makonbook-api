import type { Dict } from '../types';

// The school's employees (staff/EmployeesPage.tsx, spec 44) and the
// signed-in person's profile (pages/Profile.tsx), which shows what the office
// keeps there.

export const ru: Dict = {
  // The page and its filters.
  Employees: 'Сотрудники',
  '{n} working': { one: '{n} работает', few: '{n} работают', many: '{n} работают', other: '{n} работают' },
  '{n} with a photo': { one: '{n} с фото', few: '{n} с фото', many: '{n} с фото', other: '{n} с фото' },
  '{n} joined to HolliHop': { one: '{n} связан с HolliHop', few: '{n} связаны с HolliHop', many: '{n} связаны с HolliHop', other: '{n} связаны с HolliHop' },
  'Add an employee': 'Добавить сотрудника',
  'Name, phone or position': 'Имя, телефон или должность',
  'Find an employee': 'Найти сотрудника',
  Interns: 'Стажёры',
  'Those who left': 'Уволившиеся',
  'Nobody is on the list yet. Add the first employee.': 'В списке пока никого. Добавьте первого сотрудника.',
  'No one matches.': 'Никто не подходит.',
  'Left|employee': 'Не работает',
  'HolliHop teacher': 'Преподаватель HolliHop',
  'Support teacher account': 'Аккаунт преподавателя поддержки',
  'HolliHop employee': 'Сотрудник HolliHop',
  'Panel account': 'Аккаунт панели',

  // The editor.
  'Close without saving your changes?': 'Закрыть, не сохранив изменения?',
  'Changed {when} by {name}': 'Изменено: {when}, {name}',
  'Changed {when}': 'Изменено: {when}',
  Position: 'Должность',
  'Left empty, HolliHop’s is shown: {position}': 'Если оставить пустым, покажется должность из HolliHop: {position}',
  'Joined to': 'Связи',
  'Whom HolliHop or the panel knows them as: that person finds this photo and these details on their profile.':
    'Кто это в HolliHop или в панели: этот человек увидит это фото и эти данные в своём профиле.',
  'Not joined': 'Не связан',
  'A teacher, by name': 'Преподаватель, по имени',
  'A HolliHop employee, by name': 'Сотрудник HolliHop, по имени',
  'A panel account, by name': 'Аккаунт панели, по имени',
  'Two letters of the name at least.': 'Хотя бы две буквы имени.',
  'Joined to {name}': 'Связан с: {name}',
  'Joined to another employee': 'Связан с другим сотрудником',
  'Someone chosen under “Joined to” is another employee’s already. Take them off that employee first.':
    'Кто-то из выбранных в «Связях» уже связан с другим сотрудником. Сначала уберите его у того сотрудника.',
  'HolliHop isn’t answering now. Try again in a minute.': 'HolliHop сейчас не отвечает. Попробуйте через минуту.',
  'Marked as left on {date}.': 'Не работает, отмечено {date}.',
  'Working here.': 'Работает здесь.',
  'Working again': 'Снова работает',
  'Mark as left': 'Отметить уход',
  'Remove employee': 'Убрать сотрудника',
  'Remove {name} from the employees? Their own photo goes with them; a teacher’s portrait stays.':
    'Убрать сотрудника {name} из списка? Его фото удалится, портрет преподавателя останется.',

  // The photo.
  Photo: 'Фото',
  '{name}’s photo': 'Фото: {name}',
  'Replace {name}’s portrait on the results board and in the app with a new photo?':
    'Заменить портрет преподавателя {name} на доске результатов и в приложении новым фото?',
  'Remove {name}’s photo? It is their portrait too, so it goes from the results board and the app.':
    'Убрать фото сотрудника {name}? Это и его портрет, поэтому он пропадёт с доски результатов и из приложения.',
  'Remove {name}’s photo?': 'Убрать фото сотрудника {name}?',
  'This photo is also their portrait on the results board and in the app.': 'Это фото также портрет преподавателя на доске результатов и в приложении.',
  'A photo added here becomes their portrait on the results board and in the app.':
    'Фото, добавленное здесь, станет портретом преподавателя на доске результатов и в приложении.',
  'Cropped to 3 by 4, like the portraits.': 'Обрезается до 3 на 4, как портреты.',
  'Add the employee first, then their photo.': 'Сначала добавьте сотрудника, потом его фото.',

  // The profile.
  'Your profile': 'Ваш профиль',
  'Your photo is set by the office.': 'Ваше фото добавляет администрация.',
  'In the panel': 'В панели',
  'The office hasn’t put you on the employees’ list yet.': 'Администрация пока не внесла вас в список сотрудников.',

  'Telegram usernames for parents':
    'Имена в Telegram для родителей',
  'Teachers set these in their own profile, and parents of their students see them. Open one to check whose it is.':
    'Преподаватели указывают их в своём профиле, и родители их учеников их видят. Откройте имя, чтобы проверить, чьё оно.',
  'Parents see it':
    'Родители видят',
  'Not confirmed yet':
    'Ещё не подтверждено',
  'Take away {name}’s Telegram username? Parents stop seeing it at once; the teacher can give another.':
    'Убрать имя в Telegram у {name}? Родители сразу перестанут его видеть; преподаватель сможет указать другое.',
  'Telegram for parents':
    'Telegram для родителей',
};

export const uz: Dict = {
  Employees: 'Xodimlar',
  '{n} working': '{n} kishi ishlaydi',
  '{n} with a photo': '{n} kishining surati bor',
  '{n} joined to HolliHop': '{n} kishi HolliHop bilan bogʻlangan',
  'Add an employee': 'Xodim qoʻshish',
  'Name, phone or position': 'Ism, telefon yoki lavozim',
  'Find an employee': 'Xodimni topish',
  Interns: 'Stajyorlar',
  'Those who left': 'Ishdan ketganlar',
  'Nobody is on the list yet. Add the first employee.': 'Roʻyxatda hozircha hech kim yoʻq. Birinchi xodimni qoʻshing.',
  'No one matches.': 'Mos keladigan hech kim yoʻq.',
  'Left|employee': 'Ishdan ketgan',
  'HolliHop teacher': 'HolliHop oʻqituvchisi',
  'Support teacher account': 'Qoʻshimcha yordam oʻqituvchisi akkaunti',
  'HolliHop employee': 'HolliHop xodimi',
  'Panel account': 'Panel akkaunti',

  'Close without saving your changes?': 'Oʻzgarishlar saqlanmasdan yopilsinmi?',
  'Changed {when} by {name}': 'Oʻzgartirildi: {when}, {name}',
  'Changed {when}': 'Oʻzgartirildi: {when}',
  Position: 'Lavozim',
  'Left empty, HolliHop’s is shown: {position}': 'Boʻsh qolsa, HolliHopdagi lavozim koʻrsatiladi: {position}',
  'Joined to': 'Bogʻlanishlar',
  'Whom HolliHop or the panel knows them as: that person finds this photo and these details on their profile.':
    'HolliHop yoki panelda bu kim: oʻsha kishi bu surat va maʼlumotlarni oʻz profilida koʻradi.',
  'Not joined': 'Bogʻlanmagan',
  'A teacher, by name': 'Oʻqituvchi, ism boʻyicha',
  'A HolliHop employee, by name': 'HolliHop xodimi, ism boʻyicha',
  'A panel account, by name': 'Panel akkaunti, ism boʻyicha',
  'Two letters of the name at least.': 'Ismdan kamida ikki harf.',
  'Joined to {name}': '{name} bilan bogʻlangan',
  'Joined to another employee': 'Boshqa xodim bilan bogʻlangan',
  'Someone chosen under “Joined to” is another employee’s already. Take them off that employee first.':
    '«Bogʻlanishlar»da tanlangan kishi allaqachon boshqa xodimga bogʻlangan. Avval uni oʻsha xodimdan olib tashlang.',
  'HolliHop isn’t answering now. Try again in a minute.': 'HolliHop hozir javob bermayapti. Bir daqiqadan soʻng urinib koʻring.',
  'Marked as left on {date}.': 'Ishdan ketgan deb {date} kuni belgilangan.',
  'Working here.': 'Shu yerda ishlaydi.',
  'Working again': 'Yana ishlaydi',
  'Mark as left': 'Ketgan deb belgilash',
  'Remove employee': 'Xodimni olib tashlash',
  'Remove {name} from the employees? Their own photo goes with them; a teacher’s portrait stays.':
    '{name} xodimlar roʻyxatidan olib tashlansinmi? Uning surati ham oʻchadi, oʻqituvchi portreti qoladi.',

  Photo: 'Surat',
  '{name}’s photo': '{name} surati',
  'Replace {name}’s portrait on the results board and in the app with a new photo?':
    '{name} portretini natijalar taxtasida va ilovada yangi surat bilan almashtirasizmi?',
  'Remove {name}’s photo? It is their portrait too, so it goes from the results board and the app.':
    '{name} suratini olib tashlaysizmi? Bu uning portreti ham, shuning uchun u natijalar taxtasidan va ilovadan ham yoʻqoladi.',
  'Remove {name}’s photo?': '{name} suratini olib tashlaysizmi?',
  'This photo is also their portrait on the results board and in the app.': 'Bu surat natijalar taxtasida va ilovada uning portreti hamdir.',
  'A photo added here becomes their portrait on the results board and in the app.':
    'Bu yerda qoʻshilgan surat natijalar taxtasida va ilovada uning portretiga aylanadi.',
  'Cropped to 3 by 4, like the portraits.': 'Portretlar kabi 3 ga 4 nisbatda qirqiladi.',
  'Add the employee first, then their photo.': 'Avval xodimni qoʻshing, keyin suratini.',

  'Your profile': 'Profilingiz',
  'Your photo is set by the office.': 'Suratingizni maʼmuriyat qoʻyadi.',
  'In the panel': 'Panelda',
  'The office hasn’t put you on the employees’ list yet.': 'Maʼmuriyat sizni hali xodimlar roʻyxatiga kiritmagan.',

  'Telegram usernames for parents':
    'Ota-onalar uchun Telegram nomlari',
  'Teachers set these in their own profile, and parents of their students see them. Open one to check whose it is.':
    'Oʻqituvchilar ularni oʻz profilida kiritadi, oʻquvchilarining ota-onalari koʻradi. Kimniki ekanini tekshirish uchun oching.',
  'Parents see it':
    'Ota-onalar koʻradi',
  'Not confirmed yet':
    'Hali tasdiqlanmagan',
  'Take away {name}’s Telegram username? Parents stop seeing it at once; the teacher can give another.':
    '{name}ning Telegram nomi olib tashlansinmi? Ota-onalarga darhol koʻrinmay qoladi; oʻqituvchi boshqasini kiritishi mumkin.',
  'Telegram for parents':
    'Ota-onalar uchun Telegram',
};
