import type { Dict } from '../types';

// The pages in src/pages: attendance, HolliHop, rating, parents, activity, reports, Arena moderation, admins.

export const ru: Dict = {
  'English': 'Английский',
  'Advanced': 'Продвинутый',
  'Pre-SAT': 'Подготовительный',
  'Foundation': 'Базовый',
  'All placement departments': 'Все отделы',
  'Below 500': 'Ниже 500',
  'Without calculator': 'Без калькулятора',
  'Calculator allowed': 'С калькулятором',
  'Level Check contacts': 'Контакты тестирования',
  'Reload contacts': 'Обновить контакты',
  'Submitted at': 'Время отправки',
  'Student name': 'Имя ученика',
  'Contact number': 'Контактный номер',
  'Test subject': 'Предмет теста',
  'Placement result': 'Результат тестирования',
  'Awaiting result': 'Ожидается результат',
  'No Level Check contacts yet': 'Заявок на тестирование пока нет',
  'Newer contacts': 'Более новые заявки',
  'Older contacts': 'Более ранние заявки',
  // Admins (Access.tsx).
  'HolliHop teacher {id}': 'Преподаватель HolliHop {id}',
  'HolliHop employee {id}': 'Сотрудник HolliHop {id}',
  'SATMAKON account, {username}': 'Аккаунт SATMAKON, {username}',
  'Your role can’t give this role, or change someone who has it.': 'Ваша роль не может выдавать эту роль или менять тех, у кого она есть.',
  'You can’t change or remove your own access.': 'Свой доступ нельзя изменить или убрать.',
  'HolliHop lists this person as fired.': 'В HolliHop этот человек числится уволенным.',
  'HolliHop (or, for a teacher, SATMAKON) has no one with this id.': 'В HolliHop (а для преподавателя в SATMAKON) нет никого с таким id.',
  'Someone already has this username. Choose another.': 'Это имя пользователя уже занято. Выберите другое.',
  'A username is 3 to 30 characters: latin letters, digits, “_” or “.”, starting with a letter.':
    'Имя пользователя: от 3 до 30 символов, латинские буквы, цифры, «_» или «.», в начале буква.',
  'Ask a manager, the CEO or the IT moderator to change who can use the panel.':
    'Чтобы изменить, кто пользуется панелью, обратитесь к менеджеру, CEO или IT-модератору.',
  'Take away {name}’s access? They’re signed out at once.': 'Забрать доступ у пользователя {name}? Сеанс сразу завершится.',
  'Take away this person’s access? They’re signed out at once.': 'Забрать доступ у этого человека? Сеанс сразу завершится.',
  'Their SATMAKON account is deleted with it.': 'Вместе с ним удалится и аккаунт SATMAKON.',
  'Their password works until they use the new link.': 'Старый пароль работает, пока не использована новая ссылка.',
  'Make a new setup link for {name}? Any earlier link stops working.':
    'Создать новую ссылку для пароля пользователю {name}? Прежние ссылки перестанут работать.',
  'Who can use the panel, and as what. Everyone signs in with their own HolliHop login, or a SATMAKON account if HolliHop doesn’t list them.':
    'Кто может пользоваться панелью и в какой роли. Каждый входит со своим логином HolliHop или с аккаунтом SATMAKON, если его нет в HolliHop.',
  People: 'Люди',
  'Give access': 'Дать доступ',
  'Couldn’t make a new link': 'Не удалось создать ссылку',
  'Couldn’t take the access away': 'Не удалось забрать доступ',
  'Last sign-in': 'Последний вход',
  'Not signed in yet': 'Ещё не входили',
  '(you)': '(вы)',
  Never: 'Никогда',
  'New link': 'Новая ссылка',
  'Set on the server': 'Задаётся на сервере',
  'The CEO or the IT moderator changes this': 'Это меняет CEO или IT-модератор',
  'Nobody yet.': 'Пока никого.',
  'Change {name}': 'Изменить доступ: {name}',
  'Change their access': 'Изменить доступ',
  'Give someone access': 'Выдать доступ',
  'In HolliHop': 'Есть в HolliHop',
  'New SATMAKON account': 'Новый аккаунт SATMAKON',
  'First name and surname': 'Имя и фамилия',
  'Latin letters, digits, “_” or “.”, starting with a letter. They sign in with it.':
    'Латинские буквы, цифры, «_» или «.», в начале буква. С ним входят в панель.',
  'After saving you get a link to send them. It works once, for 48 hours: they choose their own password there.':
    'После сохранения вы получите ссылку, которую нужно ему отправить. Она одноразовая и действует 48 часов: по ней он сам задаст пароль.',
  'An admin sees only these branches. Every other role sees all of them.': 'Администратор видит только эти филиалы. Остальные роли видят все.',
  'Make the account': 'Создать аккаунт',
  'Choose a role.': 'Выберите роль.',
  'Choose at least one branch.': 'Выберите хотя бы один филиал.',
  Person: 'Человек',
  'A teacher or HolliHop staff, by name': 'Преподаватель или сотрудник HolliHop, по имени',
  'Given {role} ({branches})': 'Выдана роль «{role}» ({branches})',
  'Given {role}': 'Выдана роль «{role}»',
  'Access taken away (was {role}, {branches})': 'Доступ забран (была роль «{role}», {branches})',
  'Access taken away (was {role})': 'Доступ забран (была роль «{role}»)',
  '{from} to {to} ({branches})': 'Роль «{from}» сменилась на «{to}» ({branches})',
  '{from} to {to}|role': 'Роль «{from}» сменилась на «{to}»',
  'Branches changed to {branches}': 'Филиалы изменены: {branches}',
  'No changes yet.': 'Изменений пока нет.',
  'What changed': 'Что изменилось',
  By: 'Автор',
  'A SATMAKON account': 'Аккаунт SATMAKON',
  'On the server': 'На сервере',
  'Waiting for a password': 'Ждёт пароля',
  'Link expired': 'Ссылка истекла',
  'link works until {when}': 'ссылка работает до {when}',
  'make a new link': 'создайте новую ссылку',
  'Send this link to {name}': 'Отправьте ссылку пользователю {name}',
  'It works once, until {when}. Whoever opens it sets the password, so send it to {name} alone, in a private message. Then they sign in with “SATMAKON account”, username {username}. This page won’t show the link again.':
    'Она работает один раз, до {when}. Кто её откроет, тот и задаст пароль, поэтому отправьте её только пользователю {name}, в личном сообщении. Затем он входит через «Аккаунт SATMAKON» с именем пользователя {username}. Больше эта страница ссылку не покажет.',
  'Setup link': 'Ссылка для пароля',
  Copied: 'Скопировано',
  Copy: 'Копировать',

  // Who uses the platform (Activity.tsx).
  'Who uses the platform': 'Кто пользуется платформой',
  'Different people who signed in and used it, the whole school. Counted since this report was switched on; nothing earlier is known.':
    'Сколько разных людей входили и пользовались платформой, по всей школе. Считается с момента включения отчёта; более ранних данных нет.',
  'Couldn’t load the report': 'Не удалось загрузить отчёт',
  'Last 15 days': 'Последние 15 дней',
  'Last 30 days': 'Последние 30 дней',
  'Families: a parent counts by their child': 'Семьи: родитель считается по ребёнку',

  // Arena moderation (Arena.tsx). Players’ messages and the check’s reasons stay as written.
  Rude: 'Грубость',
  Cheating: 'Читерство',
  Spam: 'Спам',
  'Their name': 'Имя игрока',
  'Something else': 'Другое',
  Insult: 'Оскорбление',
  Harassment: 'Травля',
  Hate: 'Ненависть',
  Sexual: 'Сексуальный контент',
  'Violence or threats': 'Насилие или угрозы',
  'Self-harm': 'Самоповреждение',
  Swearing: 'Мат',
  'Drugs, alcohol or betting': 'Наркотики, алкоголь или ставки',
  'Spam or advertising': 'Спам или реклама',
  'Contact details': 'Контакты',
  'Leaked answers': 'Слив ответов',
  'Pretends to be staff': 'Выдаёт себя за сотрудника',
  Other: 'Другое',
  'Global chat': 'Общий чат',
  'A match’s chat': 'Чат матча',
  'A direct chat': 'Личный чат',
  'Open reports': 'Открытые жалобы',
  Closed: 'Закрытые',
  'Taken down': 'Удалено',
  Muted: 'Ограничены',
  'Students’ reports from the Arena, what the automatic check made of them, the chat messages it took down, and who can’t write for now. Anything it did can be undone.':
    'Жалобы учеников из Арены, что о них решила автоматическая проверка, сообщения чата, которые она удалила, и кто пока не может писать. Всё, что она сделала, можно отменить.',
  'The automatic check is on, with {model}. Chat messages reach others once it passes them; names, cup names and shared decks are checked too.':
    'Автоматическая проверка включена, модель {model}. Сообщения чата видны другим, когда она их пропустит; имена, названия кубков и общие колоды тоже проверяются.',
  'The automatic check is off': 'Автоматическая проверка выключена',
  'Nothing students write is checked, and reports wait here for a person. It turns on when {key} is set on the server ({doc}).':
    'То, что пишут ученики, не проверяется, а жалобы ждут здесь, пока их разберёт человек. Проверка включится, когда на сервере задан {key} ({doc}).',
  'Being checked': 'Проверяется',
  'Not for the check: a person decides on cheating.': 'Не для проверки: о читерстве решает человек.',
  'Waiting for a person': 'Ждут человека',
  'Not checked: its writer doesn’t let the AI read it. Please look at it yourself.': 'Не проверено: автор не разрешает ИИ читать это. Посмотрите, пожалуйста, сами.',
  'Cup name': 'Название кубка',
  'Word deck': 'Набор слов',
  'Couldn’t load the texts': 'Не удалось загрузить тексты',
  'Some people don’t let the AI read what they write. Their new names, cup names and shared decks wait here, and other people see them once you accept them.':
    'Некоторые не разрешают ИИ читать то, что они пишут. Их новые имена, названия кубков и общие наборы слов ждут здесь: другие увидят их, когда вы их примете.',
  'Nothing is waiting.': 'Ничего не ждёт.',
  Text: 'Текст',
  'Accept|text': 'Принять',
  'Refuse|text': 'Не принимать',
  'Already taken down.': 'Уже удалено.',
  'Took the message down.': 'Сообщение удалено.',
  'Renamed the cup (was “{name}”) and unlisted it.': 'Кубок переименован (был «{name}») и скрыт из списка.',
  'Undone by the office.': 'Отменено администрацией.',
  'Couldn’t check': 'Не удалось проверить',
  'Looks fine': 'Всё в порядке',
  '(deleted)': '(удалено)',
  'Someone gone': 'Удалённый игрок',
  'Taken down by the office': 'Удалено администрацией',
  'Shown as {username}': 'Виден как {username}',
  'teacher {id}': 'преподаватель {id}',
  'student {id}': 'ученик {id}',
  'Cup “{name}”': 'Кубок «{name}»',
  'Code {code}, listed': 'Код {code}, в списке',
  'Code {code}, unlisted': 'Код {code}, скрыт из списка',
  Gone: 'Удалено',
  'Couldn’t load the reports': 'Не удалось загрузить обращения',
  'Nothing closed yet.': 'Закрытых пока нет.',
  'Nothing open. Reports students send from the Arena show up here; the check closes the clear ones itself.':
    'Открытых нет. Здесь появляются жалобы учеников из Арены; очевидные проверка закрывает сама.',
  'Couldn’t change it': 'Не удалось изменить',
  'Sent|when': 'Отправлено',
  About: 'О чём',
  Report: 'Жалоба',
  'The check': 'Проверка',
  'by {name}|reporter': 'Автор жалобы: {name}',
  'by someone gone': 'Автор удалён',
  'Take down': 'Удалить',
  'Couldn’t load the messages': 'Не удалось загрузить сообщения',
  'Nothing taken down in the last two weeks.': 'За последние две недели ничего не удалено.',
  'A message suggests a student may hurt themselves': 'Судя по сообщению, ученик может причинить себе вред',
  '{n} message suggests a student may hurt themselves': {
    one: 'Судя по {n} сообщению, ученик может причинить себе вред',
    few: 'Судя по {n} сообщениям, ученик может причинить себе вред',
    many: 'Судя по {n} сообщениям, ученик может причинить себе вред',
    other: 'Судя по {n} сообщения, ученик может причинить себе вред',
  },
  'They are marked Self-harm below. Please make sure someone at the school checks on the student today.':
    'Ниже они отмечены как «Самоповреждение». Пожалуйста, убедитесь, что сегодня кто-то в школе поговорит с учеником.',
  'Couldn’t put it back': 'Не удалось вернуть',
  Writer: 'Автор',
  Message: 'Сообщение',
  Why: 'Причина',
  '{where}, written {when}': '{where}, написано {when}',
  'By the office': 'Удалила администрация',
  'By the check': 'Удалила проверка',
  'Put back': 'Вернуть',
  'Couldn’t load who is muted': 'Не удалось загрузить ограничения',
  'Nobody is muted. Three messages taken down in a day mute a player for an hour, five for a day.':
    'Ограничений нет. Три удалённых за день сообщения лишают игрока права писать на час, пять на сутки.',
  'Couldn’t lift it': 'Не удалось снять ограничение',
  Player: 'Игрок',
  'Can write again': 'Снова сможет писать',
  Lift: 'Снять',

  // Teacher corrections (Corrections.tsx).
  'Not scanned': 'Без скана',
  'Marks teachers changed by hand, for lessons in the period.': 'Отметки, которые преподаватели изменили вручную, по урокам за выбранный период.',
  'to|date': 'по',
  'Students who were absent or hadn’t scanned, marked present or late by the teacher':
    'Ученики, которые отсутствовали или не отсканировали код, а преподаватель отметил их пришедшими или опоздавшими',
  'Made present': 'Отмечены пришедшими',
  'All corrections': 'Все исправления',
  'Lessons corrected': 'Уроков с исправлениями',
  'Lessons taken': 'Уроков проведено',
  'No teacher changed a mark in this period.': 'За этот период преподаватели не меняли отметки.',
  'Changes by {name}': 'Изменения: {name}',
  'All changes, newest first': 'Все изменения, сначала новые',
  'Show everyone’s': 'Показать всех',
  Lesson: 'Урок',
  'No changes.': 'Изменений нет.',
  'Showing the newest {n}. Narrow the dates to see older ones.': 'Показаны последние {n}. Сузьте даты, чтобы увидеть более ранние.',

  // HolliHop issues (Issues.tsx).
  'No phone number': 'Нет номера телефона',
  'Phone number isn’t valid': 'Неверный номер телефона',
  'Phone number shared': 'Номер у нескольких людей',
  'Phone number of a web account': 'Номер веб-аккаунта',
  'Phone number of a support teacher’s account': 'Номер аккаунта преподавателя поддержки',
  'Teacher fired': 'Преподаватель уволен',
  'Lessons are still scheduled, but the only teacher on the schedule is fired.': 'Уроки ещё в расписании, но единственный преподаватель в нём уволен.',
  'Put the new teacher on the schedule, or close the group.': 'Поставьте в расписание нового преподавателя или закройте группу.',
  'Lessons are scheduled, but no teacher is on the schedule.': 'Уроки в расписании есть, а преподавателя в нём нет.',
  'Add the teacher to the schedule, or close the group.': 'Добавьте преподавателя в расписание или закройте группу.',
  'No students': 'Нет учеников',
  'Nobody is on the list; the last lesson anyone attended was {date}.': 'В списке никого; последний урок, на который кто-то пришёл, был {date}.',
  'Nobody is on the list, and the group isn’t new.': 'В списке никого, и группа не новая.',
  'If it has finished, end its schedule in HolliHop. If not, add its students.':
    'Если группа закончилась, завершите её расписание в HolliHop. Если нет, добавьте учеников.',
  'Its Google, Telegram and email sign-ins and its photo move to the teacher {who}. Its student work (practice, vocabulary, roadmap) is deleted: a teacher has none.':
    'Способы входа (Google, Telegram, почта) и фото веб-аккаунта перейдут к преподавателю {who}. Ученическая работа в нём (практика, словарь, дорожная карта) удалится: у преподавателя её нет.',
  'Its sign-ins, photo and everything it did (practice, vocabulary, roadmap) move to the student {who}.':
    'Способы входа, фото и всё, что в нём сделано (практика, словарь, дорожная карта), перейдут к ученику {who}.',
  'Merge the web account with {phone} into {who}?': 'Объединить веб-аккаунт с номером {phone} с аккаунтом {who}?',
  'The web account is removed and {phone} signs {who} in from now on (with their own password, or the last 4 digits of the number if they never set one).':
    'Веб-аккаунт удалится, и дальше по номеру {phone} будет входить {who} (со своим паролем или по последним 4 цифрам номера, если пароль не задан).',
  'Only if they are the same person.': 'Только если это один и тот же человек.',
  'HolliHop issues': 'Проблемы в HolliHop',
  'Fix these in HolliHop; they clear here after the next sync, within 15 minutes.':
    'Исправьте их в HolliHop: отсюда они исчезнут после следующей синхронизации, в течение 15 минут.',
  'Not merged': 'Не объединено',
  'Merged. The number signs them in now.': 'Объединено. Теперь вход по этому номеру.',
  'Couldn’t load the issues': 'Не удалось загрузить проблемы',
  'Groups to fix': 'Группы на исправление',
  'Groups with lessons still scheduled that nobody can take attendance for. They’re left out of {lessons}. Most are finished groups whose schedule was never closed.':
    'Группы с уроками в расписании, по которым никто не может отметить посещаемость. Их нет в разделе {lessons}. Чаще всего это закончившиеся группы с незакрытым расписанием.',
  Problem: 'Проблема',
  'What to do': 'Что сделать',
  'Next lesson': 'Следующий урок',
  Individual: 'Индивидуально',
  'since {date}': 'с {date}',
  'Every group with lessons has a teacher and students.': 'У всех групп с уроками есть преподаватель и ученики.',
  'People who can’t sign in': 'Кто не может войти',
  'Students and teachers whose phone number in HolliHop is missing, invalid, or shared with someone else.':
    'Ученики и преподаватели, у которых в HolliHop нет номера телефона, он неверный или совпадает с чужим.',
  'Phone in HolliHop': 'Телефон в HolliHop',
  Since: 'С какого дня',
  'Student, HolliHop id {id}': 'Ученик, id в HolliHop {id}',
  'Teacher, HolliHop id {id}': 'Преподаватель, id в HolliHop {id}',
  'Merging…': 'Объединяем…',
  'Same person: merge accounts': 'Один человек: объединить аккаунты',
  'Everyone’s phone number is fine.': 'У всех номера в порядке.',

  // Lessons of a day (Lessons.tsx) and one lesson (Session.tsx).
  'Taken|attendance': 'Отмечено',
  'In progress': 'Идёт',
  'Not taken': 'Не отмечено',
  Upcoming: 'Впереди',
  'Lessons and their attendance': 'Уроки и посещаемость',
  'Previous day': 'Предыдущий день',
  'Next day': 'Следующий день',
  'Couldn’t load the lessons': 'Не удалось загрузить уроки',
  'No lessons on this day in HolliHop.': 'В HolliHop на этот день уроков нет.',
  'Attendance taken': 'Посещаемость отмечена',
  'Attended ({n} late)': 'Пришли (с опозданием: {n})',
  Attended: 'Пришли',
  '{group}: open attendance': '{group}: открыть посещаемость',
  '{n}/{total} attended': '{n} из {total} пришли',
  '{n} late': 'с опозданием: {n}',
  '{n} absent': 'не пришли: {n}',
  '“Not taken”: the teacher didn’t start attendance in the app. Mark that lesson in HolliHop.':
    '«Не отмечено»: преподаватель не начал отметку в приложении. Отметьте этот урок в HolliHop.',
  'Groups with no teacher, or finished groups still on HolliHop’s schedule, aren’t listed here: see {link}.':
    'Группы без преподавателя и закончившиеся группы, что остались в расписании HolliHop, здесь не показаны: см. {link}.',
  'not scanned': 'без скана',
  present: 'был',
  late: 'опоздал',
  absent: 'не был',
  'No such lesson': 'Такого урока нет',
  'It doesn’t exist, or it’s in a branch you don’t have access to.': 'Его не существует, или он в филиале, к которому у вас нет доступа.',
  'Finished|lesson': 'Завершён',
  'Started by {name} at {time}.': 'Отметка начата в {time} ({name}).',
  'Finished automatically at {time}.': 'Завершена автоматически в {time}.',
  'Finished by the teacher at {time}.': 'Завершена преподавателем в {time}.',
  'Late means scanned after {time}.': 'Опоздание: скан после {time}.',
  'Couldn’t change the mark': 'Не удалось изменить отметку',
  Mark: 'Отметка',
  How: 'Как',
  'Mark for {name}': 'Отметка: {name}',
  'No students on this lesson’s list.': 'В списке этого урока нет учеников.',
  'Your corrections are saved with your name and sent to HolliHop; the teacher can’t change them back. Billing isn’t touched here: an absence stays billed unless you unbill it in HolliHop.':
    'Ваши исправления сохраняются с вашим именем и уходят в HolliHop; преподаватель не может их отменить. Оплата здесь не меняется: пропуск остаётся оплачиваемым, пока вы не снимете оплату в HolliHop.',
  'Scanned at {time}': 'Скан в {time}',
  Scanned: 'Скан',
  'Marked by the teacher': 'Отметил преподаватель',
  'Corrected by the office': 'Исправила администрация',
  'Didn’t scan': 'Без скана',
  'Waiting for a scan': 'Ждём скан',
  '{n} change': {
    one: '{n} изменение',
    few: '{n} изменения',
    many: '{n} изменений',
    other: '{n} изменения',
  },
  'Nothing yet.': 'Пока ничего.',
  '{name} scanned: {mark}': '{name}: скан, {mark}',
  '{name} didn’t scan: {mark} when attendance finished': '{name}: без скана, {mark} после завершения отметки',
  'by {name} (office)': '{name} (администрация)',
  'by {name} (teacher)': '{name} (преподаватель)',
  unknown: 'неизвестно',

  // Parents (Parents.tsx).
  '{when}, written in Uzbek': '{when}, на узбекском',
  '{when}, written in Russian': '{when}, на русском',
  'Parents follow their child in the app with the child’s 5-digit parent code: lessons, homework, grades and the teachers’ phone numbers, read only. Students find their code in the app’s Profile.':
    'Родители следят за ребёнком в приложении по его 5-значному коду для родителей: уроки, домашние задания, оценки и телефоны преподавателей, только просмотр. Ученики находят код в профиле приложения.',
  'Show reports': 'Показать обращения',
  'To answer': 'Без ответа',
  Handled: 'Обработано',
  'No reports to answer. 🎉': 'Нет обращений без ответа. 🎉',
  'No handled reports yet.': 'Обработанных обращений пока нет.',
  'Handled by {name}, {when}': 'Обработано: {name}, {when}',
  'Answer: {reply}': 'Ответ: {reply}',
  'Answer the parent sees in the app (optional, in their language)': 'Ответ, который родитель увидит в приложении (необязательно, на его языке)',
  'Mark handled': 'Отметить обработанным',
  'Find a parent code': 'Найти код для родителей',
  'For a parent who asks the office. Give the code only to the student’s own parent: it shows where the child is and when, and their grades.':
    'Для родителя, который обратился в администрацию. Давайте код только родителю самого ученика: по нему видно, где ребёнок и когда, и его оценки.',
  'Student’s name': 'Имя ученика',
  'Couldn’t search': 'Не удалось выполнить поиск',
  'No current student of your branches by that name.': 'В ваших филиалах нет текущего ученика с таким именем.',
  Classes: 'Группы',
  'Parent code': 'Код для родителей',

  // Lesson calendars (RatingCalendars.tsx).
  'Must be rated': 'Оценивание обязательно',
  'Not required': 'Не обязательно',
  'Which groups’ lessons must be rated. Lesson days come from HolliHop’s schedule; cancel a day or add a lesson here.':
    'Уроки каких групп нужно оценивать. Дни уроков берутся из расписания HolliHop; здесь можно отменить день или добавить урок.',
  'Group or teacher': 'Группа или преподаватель',
  'Which groups': 'Какие группы',
  'Switch on {n} group? Their students will have to be rated every week, and missed ratings are fined.': {
    one: 'Включить {n} группу? Её учеников нужно будет оценивать каждую неделю, за пропущенные оценки будут штрафы.',
    few: 'Включить {n} группы? Их учеников нужно будет оценивать каждую неделю, за пропущенные оценки будут штрафы.',
    many: 'Включить {n} групп? Их учеников нужно будет оценивать каждую неделю, за пропущенные оценки будут штрафы.',
    other: 'Включить {n} группы? Их учеников нужно будет оценивать каждую неделю, за пропущенные оценки будут штрафы.',
  },
  'Switch on the {n} group shown': { one: 'Включить {n} показанную группу', few: 'Включить {n} показанные группы', many: 'Включить {n} показанных групп', other: 'Включить {n} показанной группы' },
  'Lesson days': 'Дни уроков',
  'This week’s lessons after the changes. The ones in bold must be rated when the group is switched on.':
    'Уроки этой недели с учётом изменений. Выделенные жирным нужно оценивать, когда группа включена.',
  'This week': 'Эта неделя',
  'Nobody on the schedule': 'В расписании никого',
  None: 'Нет',
  'No lessons': 'Нет уроков',
  'Change a day': 'Изменить день',
  '{group}: lessons must be rated': '{group}: уроки нужно оценивать',
  'Last switched by {name}': 'Последнее переключение: {name}',
  'No groups with lessons in these branches.': 'В этих филиалах нет групп с уроками.',
  'No groups match.': 'Подходящих групп нет.',
  'No lesson': 'Нет урока',
  'Extra lesson': 'Дополнительный урок',
  'No reason given': 'Без причины',
  'Take back the change of {date}': 'Отменить изменение на {date}',
  'Take this change back': 'Отменить это изменение',
  'What changes': 'Что меняется',
  'No lesson that day': 'В этот день урока нет',
  'An extra lesson': 'Дополнительный урок',
  'Why (a holiday, a make-up lesson…)': 'Почему (праздник, отработка…)',
  Reason: 'Причина',
  'Save the change': 'Сохранить изменение',
  'Today and later days only. A past lesson that shouldn’t have counted: waive its fines under Missed ratings.':
    'Только сегодня и позже. Если прошедший урок не должен был считаться, спишите его штрафы в разделе «Неоценённые уроки».',

  // Weekly ratings (RatingWeeks.tsx, RatingSettings.tsx).
  'From {date} each student of a group that is switched on is rated once a week; single lessons needn’t be. A week with every lesson cancelled needs nothing.':
    'С {date} во включённой группе каждого ученика нужно оценить один раз в неделю, а не за каждый урок. Если все уроки недели отменены, оценивать не нужно.',
  'By week and day': 'По неделям и дням',
  'Week or day': 'Неделя или день',
  'Lesson or week': 'Урок или неделя',
  'On since {date}': 'Действует с {date}',
  'Begins on {date}': 'Начнётся {date}',
  'A teacher rates each student of a group once a week, 0 to 5, by Sunday 23:59, instead of lesson by lesson. A rating of a single lesson counts for its week too.':
    'Преподаватель оценивает каждого ученика группы раз в неделю, от 0 до 5, до воскресенья 23:59, а не после каждого урока. Оценка за отдельный урок тоже засчитывается за неделю.',
  'Only groups that are switched on under Lesson calendars must be rated. Each student missed is one fine of {amount} soʻm a week.':
    'Оценивать обязательно только группы, включённые в разделе «Календари уроков». За каждого неоценённого ученика один штраф {amount} сум в неделю.',
  'Nobody is fined for a week without lessons, for a student who was absent from every lesson or who joined on the day of the last one.':
    'Штрафа нет за неделю без уроков, за ученика, который пропустил все уроки недели или пришёл в группу только в день последнего.',
  'A week is counted on Monday at 12:00, so ratings from a phone that had no connection can still come. Extra days move that too.':
    'Неделя подсчитывается в понедельник в 12:00, чтобы успели прийти оценки с телефона, у которого не было связи. Дополнительные дни сдвигают и это время.',
  'The weeks before the Monday you choose stay as they are, with the rules of today.':
    'Недели до выбранного понедельника остаются как есть, по сегодняшним правилам.',
  'It has begun, so the day can’t be changed any more. To stop asking a group for ratings, switch it off under Lesson calendars.':
    'Еженедельные оценки уже начались, поэтому день изменить нельзя. Чтобы группу больше не нужно было оценивать, выключите её в разделе «Календари уроков».',
  'Begin weekly ratings on Monday, {date}? You can change it until then, not after.':
    'Начать еженедельные оценки в понедельник, {date}? Изменить это можно до этого дня, но не после.',
  'Begin on Monday': 'Начать с понедельника',
  'Change the day': 'Изменить день',
  'Set the day': 'Назначить день',
  'Don’t begin': 'Не начинать',
  'First make sure that the teachers have the new version of the app: only it can rate a week.':
    'Сначала убедитесь, что у преподавателей новая версия приложения: только в ней можно оценить неделю.',
  Missing: 'Не хватает',
  '{week}, this week': '{week}, эта неделя',
  'The week before': 'Предыдущая неделя',
  'The week after': 'Следующая неделя',
  'Couldn’t load the week': 'Не удалось загрузить неделю',
  'This week is rated by lesson': 'Эта неделя оценивается по урокам',
  'Weekly ratings begin on Monday, {date}.': 'Еженедельные оценки начнутся в понедельник, {date}.',
  'No Monday is set yet for weekly ratings to begin.': 'День начала еженедельных оценок ещё не назначен.',
  'Open the rules': 'Открыть правила',
  'This week has closed. Ratings on their way are taken until {when}; what is missing then becomes a fine.':
    'Эта неделя закрыта. Оценки, которые ещё в пути, принимаются до {when}; за то, чего не хватит, будут штрафы.',
  'This week is closed.': 'Эта неделя закрыта.',
  'Teachers can rate this week until {date}, 23:59. What is missing becomes a fine on {when}.':
    'Преподаватели могут оценить эту неделю до {date}, 23:59. За то, чего не хватит, будут штрафы: {when}.',
  'Nothing is due this week. Switch groups on under Lesson calendars.': 'На этой неделе оценивать нечего. Включите группы в разделе «Календари уроков».',
  '{name}’s groups': 'Группы: {name}',
  Rated: 'Оценено',
  'Students not rated': 'Неоценённые ученики',
  'Nobody is missing.': 'Все оценены.',
  'Waive a fine under Missed ratings': 'Списать штраф в разделе «Неоценённые уроки»',
  '{rated} of {students}': '{rated} из {students}',
  'All rated': 'Все оценены',
  'Nothing due': 'Не требуется',

  'Switch on {n} group? Their first lessons of each week will have to be rated, and missed ratings are fined.': {
    one: 'Включить {n} группу? Первые уроки каждой недели придётся оценивать, а за неоценённые будут штрафы.',
    few: 'Включить {n} группы? Первые уроки каждой недели придётся оценивать, а за неоценённые будут штрафы.',
    many: 'Включить {n} групп? Первые уроки каждой недели придётся оценивать, а за неоценённые будут штрафы.',
    other: 'Включить {n} группы? Первые уроки каждой недели придётся оценивать, а за неоценённые будут штрафы.',
  },
  '{n} group is switched on. Each student missed in a week will be a fine of {amount} soʻm.': {
    one: 'Включена {n} группа. За каждого неоценённого ученика в неделю будет штраф {amount} сум.',
    few: 'Включены {n} группы. За каждого неоценённого ученика в неделю будет штраф {amount} сум.',
    many: 'Включено {n} групп. За каждого неоценённого ученика в неделю будет штраф {amount} сум.',
    other: 'Включено {n} группы. За каждого неоценённого ученика в неделю будет штраф {amount} сум.',
  },
  'A holiday week: mark it as off under Weekly ratings, for a branch or the whole school, until it is counted. When the platform can’t be sure what happened (HolliHop’s lesson days weren’t read, or it was down on Sunday evening), the week isn’t counted and nobody is fined.':
    'Неделя каникул: отметьте её как выходную в разделе «Еженедельные оценки», для филиала или для всей школы, пока она не подсчитана. Если платформа не может быть уверена, что было на неделе (дни уроков из HolliHop не прочитаны или она не работала в воскресенье вечером), неделя не считается и штрафов нет.',
  'This week was not counted.': 'Эта неделя не считалась.',
  'The office marked this week as off. Nothing is due in it, and nobody is fined.':
    'Офис отметил эту неделю как выходную. Оценивать её не нужно, штрафов нет.',
  'HolliHop’s lesson days of this week weren’t read, so it isn’t known which lessons were held. Nothing is due in it, and nobody is fined.':
    'Дни уроков этой недели из HolliHop не прочитаны, поэтому неизвестно, какие уроки прошли. Оценивать её не обязательно, штрафов нет.',
  'The platform was down in the last hours of this week, so it isn’t counted and nobody is fined.':
    'В последние часы этой недели платформа не работала, поэтому неделя не считается и штрафов нет.',
  'A week off': 'Выходная неделя',
  'Lesson days not known': 'Дни уроков неизвестны',
  'Not counted': 'Не считается',
  'Not counted: it isn’t known who taught the lessons':
    'Не считается: неизвестно, кто вёл уроки',
  'This week isn’t counted': 'Эта неделя не считается',
  'This week was not counted': 'Эта неделя не считалась',
  'Reason: {reason}': 'Причина: {reason}',
  'Week off': 'Выходная неделя',
  'Mark this week as off': 'Отметить неделю как выходную',
  'A holiday? Mark the week as off for a branch or the whole school until it is counted ({when}): then nobody is asked or fined.':
    'Каникулы? Отметьте неделю как выходную для филиала или всей школы, пока она не подсчитана ({when}): тогда никого не просят оценивать и штрафов нет.',
  'The whole school': 'Вся школа',
  'Take this back': 'Отменить',
  'For whom': 'Для кого',
  'Why (New Year, a holiday…)': 'Почему (Новый год, каникулы…)',
  'Mark as off': 'Отметить',

  'Only the main teacher pays a week’s fines: the one with the most of the group’s lessons that week. A substitute owes nothing; teachers with equally many lessons share them.':
    'Штрафы за неделю платит только основной преподаватель: тот, кто провёл больше всего уроков группы за эту неделю. Заменяющий ничего не платит; если уроков поровну, штраф делится.',
  'This week is waiting to be counted':
    'Эта неделя ждёт подсчёта',
  'HolliHop’s lesson days haven’t been read since the week ended. It is counted as soon as they are; if not by {when}, it isn’t counted and nobody is fined.':
    'Дни уроков из HolliHop ещё не прочитаны после конца недели. Неделя будет подсчитана, как только это произойдёт. Если этого не случится до {when}, неделя не считается и штрафов нет.',
  'The week has closed. When it is marked, its missing ratings are not fined.':
    'Неделя уже закрыта. Если её отметить, за недостающие оценки штрафов не будет.',
  'While it is marked, teachers aren’t asked to rate this week, and nobody is fined for it. They still can rate it. If you take the mark back less than a day before the week closes, or later, nobody is fined for it either.':
    'Пока неделя отмечена, преподавателей не просят её оценивать и штрафов за неё нет. Оценить её всё же можно. Если отменить отметку меньше чем за сутки до закрытия недели или позже, штрафов за неё тоже не будет.',
  'The week stays off here: the other mark covers it too.':
    'Здесь неделя останется выходной: на неё действует и другая отметка.',
  'The week isn’t counted all the same.':
    'Неделя всё равно не считается.',
  'The week is counted as if it had never been marked. No rating is missing, so there will be no fine.':
    'Неделя будет считаться так, как будто её не отмечали. Все оценки на месте, поэтому штрафов не будет.',
  'Take it back':
    'Отменить отметку',
  'For whom?':
    'Для кого?',
  '{when}: {name} marked it as off ({whose}): {reason}':
    '{when}: {name}, отмечена как выходная ({whose}): {reason}',
  '{when}: {name} took the mark back ({whose}): {reason}':
    '{when}: {name}, отметка отменена ({whose}): {reason}',
  'The week is counted as if it had never been marked. It has closed: nobody can rate it any more, and {n} missing rating becomes a fine on {when}.': {
    one: 'Неделя будет считаться так, как будто её не отмечали. Она закрыта: оценить её уже нельзя, и за {n} недостающую оценку будет штраф ({when}).',
    few: 'Неделя будет считаться так, как будто её не отмечали. Она закрыта: оценить её уже нельзя, и за {n} недостающие оценки будут штрафы ({when}).',
    many: 'Неделя будет считаться так, как будто её не отмечали. Она закрыта: оценить её уже нельзя, и за {n} недостающих оценок будут штрафы ({when}).',
    other: 'Неделя будет считаться так, как будто её не отмечали. Она закрыта: оценить её уже нельзя, и за {n} недостающей оценки будут штрафы ({when}).',
  },
  'The week is counted as if it had never been marked. It has closed: nobody can rate it any more, and {n} missing rating becomes a fine within minutes.': {
    one: 'Неделя будет считаться так, как будто её не отмечали. Она закрыта: оценить её уже нельзя, и за {n} недостающую оценку будет штраф через несколько минут.',
    few: 'Неделя будет считаться так, как будто её не отмечали. Она закрыта: оценить её уже нельзя, и за {n} недостающие оценки будут штрафы через несколько минут.',
    many: 'Неделя будет считаться так, как будто её не отмечали. Она закрыта: оценить её уже нельзя, и за {n} недостающих оценок будут штрафы через несколько минут.',
    other: 'Неделя будет считаться так, как будто её не отмечали. Она закрыта: оценить её уже нельзя, и за {n} недостающей оценки будут штрафы через несколько минут.',
  },

  'The week hasn’t begun: it is then a week like any other.':
    'Неделя ещё не началась: она станет обычной неделей.',
  'The week is then counted, and its teachers get a message now that they can rate it until {date}, 23:59. Nobody is fined for it: they were told it was a week off, and less than a day is left.':
    'Неделя будет считаться, и преподаватели сейчас получат сообщение, что её можно оценить до {date}, 23:59. Штрафов за неё не будет: им сказали, что неделя выходная, а осталось меньше суток.',
  'Everything is due again from now on. The teachers get a message now that they can rate the week until {date}, 23:59; what is missing becomes a fine on {when}.':
    'С этого момента неделю снова нужно оценить. Преподаватели сейчас получат сообщение, что это можно сделать до {date}, 23:59; за недостающее будут штрафы ({when}).',
  'No fines: the teachers were told it was a week off':
    'Без штрафов: преподавателям сказали, что неделя выходная',
  'The week is then counted for the figures only: {n} rating is missing. Nobody is fined, because the teachers were told it was a week off when they could still rate it.': {
    one: 'Неделя будет считаться только для статистики: не хватает {n} оценки. Штрафов не будет: пока неделю можно было оценить, преподавателям говорили, что она выходная.',
    few: 'Неделя будет считаться только для статистики: не хватает {n} оценок. Штрафов не будет: пока неделю можно было оценить, преподавателям говорили, что она выходная.',
    many: 'Неделя будет считаться только для статистики: не хватает {n} оценок. Штрафов не будет: пока неделю можно было оценить, преподавателям говорили, что она выходная.',
    other: 'Неделя будет считаться только для статистики: не хватает {n} оценки. Штрафов не будет: пока неделю можно было оценить, преподавателям говорили, что она выходная.',
  },

  'No fine for {n} student who wasn’t rated.': {
    one: 'Без штрафа за {n} неоценённого ученика.',
    few: 'Без штрафа за {n} неоценённых учеников.',
    many: 'Без штрафа за {n} неоценённых учеников.',
    other: 'Без штрафа за {n} неоценённого ученика.',
  },

  // Missed ratings (RatingMissed.tsx).
  '{amount} soʻm': '{amount} сум',
  'To pay': 'К оплате',
  Waived: 'Списано',
  'Ratings that were due and weren’t given by the time their lesson or week closed, and the fines for them.':
    'Обязательные оценки, которые не выставили до закрытия урока или недели, и штрафы за них.',
  Export: 'Экспорт',
  Due: 'Нужно',
  Given: 'Выставлено',
  Missed: 'Пропущено',
  'soʻm to pay': 'сум к оплате',
  'soʻm waived': 'сум списано',
  'A fine is {amount} now. Lessons are settled by themselves once they close, and weeks on Monday at 12:00.':
    'Сейчас штраф {amount}. Закрытые уроки подсчитываются сами, а недели в понедельник в 12:00.',
  'Settling…': 'Подсчитываем…',
  'Settle now': 'Подсчитать сейчас',
  'Nothing new to fine.': 'Новых штрафов нет.',
  '{n} new fine.': {
    one: '{n} новый штраф.',
    few: '{n} новых штрафа.',
    many: '{n} новых штрафов.',
    other: '{n} новых штрафа.',
  },
  'Couldn’t settle': 'Не удалось подсчитать',
  'By teacher': 'По преподавателям',
  Fines: 'Штрафы',
  'Not waived': 'Не списано',
  'No fines this month.': 'В этом месяце штрафов нет.',
  'A fine of a single lesson is split between its teachers.':
    'Штраф за отдельный урок делится между его преподавателями.',
  'By day': 'По дням',
  'Lesson day': 'День урока',
  'open|not settled': 'открыт',
  'Nothing was due this month. Switch groups on under Lesson calendars.': 'В этом месяце оценивать было нечего. Включите группы в разделе «Календари уроков».',
  '{name}’s fines': 'Штрафы: {name}',
  'Which fines': 'Какие штрафы',
  'Student not rated': 'Неоценённый ученик',
  Fine: 'Штраф',
  'None here.': 'Здесь пусто.',
  'Open again': 'Открыть снова',
  'Why (optional)': 'Почему (необязательно)',
  'Why it is waived': 'Почему списан',
  Waive: 'Списать',
  'opened again by {name}': 'снова открыт: {name}',

  // The rating’s rules (RatingSettings.tsx).
  'Weight of the newest rating': 'Вес последней оценки',
  'In a group’s month figure, the newest rating (of a lesson, or of a week) counts this much and everything before it the rest. 0.4 means 40 %.':
    'В месячном показателе группы последняя оценка (за урок или за неделю) весит столько, а все предыдущие остальное. 0,4 означает 40 %.',
  'Ratings for a group to count': 'Оценок, чтобы группа учитывалась',
  'A group counts in a student’s month once it has this many ratings in it.': 'Группа учитывается в месячном рейтинге ученика, когда у него в ней столько оценок.',
  'Groups for a place on the board': 'Групп для места в таблице',
  'A student has a place once this many of their groups count. With 2, a student in one group never has a place.':
    'Ученик получает место, когда учитывается столько его групп. При 2 ученик из одной группы места не получит.',
  'Places the board shows': 'Мест в таблице рейтинга',
  'The board lists this many students, by a first name and an initial.': 'В таблице столько учеников, по имени и первой букве фамилии.',
  'Extra days to rate':
    'Дополнительные дни на оценивание',
  '0: a lesson is rated on its own day and a week until its Sunday, until midnight. More: that many days longer. Fewer days count for weeks from the next one on: a week begun keeps the days it was given.':
    '0: урок оценивают в тот же день, а неделю до воскресенья, до полуночи. Больше: на столько дней дольше. Если дней стало меньше, для недель это действует со следующей: начатая неделя сохраняет свои дни.',
  days: 'дней',
  'Lessons a week that must be rated': 'Уроков в неделю на оценивание',
  'For a group that is switched on: its first lessons of each Monday-to-Sunday week.':
    'Для включённой группы: её первые уроки каждой недели с понедельника по воскресенье.',
  lessons: 'уроков',
  'Fine for a missed rating': 'Штраф за пропущенную оценку',
  'For each student who had to be rated, for a lesson or for a week, and wasn’t. A fine keeps the amount it was made with.':
    'За каждого ученика, которого нужно было оценить за урок или за неделю и не оценили. Сумма штрафа остаётся той, с которой он выписан.',
  'soʻm': 'сум',
  'Hour of the evening reminder': 'Час вечернего напоминания',
  'Teachers with ratings still missing are told once that evening, at this hour, Tashkent time.':
    'Преподавателям, которые ещё не всё оценили, вечером придёт одно напоминание в этот час по Ташкенту.',
  'o’clock': ':00',
  'Rating rules': 'Правила рейтинга',
  'How a month’s rating is worked out, and what teachers must do. A change applies from the moment it is saved.':
    'Как считается рейтинг за месяц и что должны делать преподаватели. Изменение действует с момента сохранения.',
  'Couldn’t load the rules': 'Не удалось загрузить правила',
  'Only a manager, the CEO or the IT moderator changes the rules.': 'Правила меняют только менеджер, CEO или IT-модератор.',
  'The month and the board': 'Месяц и таблица рейтинга',
  'What teachers must do': 'Что должны делать преподаватели',
  'Last changed by {name}, {when}': 'Последнее изменение: {name}, {when}',
  'These are the rules the platform started with.': 'Это правила, с которыми платформа начала работу.',
  'Kept off the board': 'Скрытые из таблицы',
  'Find a student by name': 'Найти ученика по имени',
  'A student kept off the board still sees their own figure, and that they aren’t shown. The others move up.':
    'Скрытый ученик по-прежнему видит свой показатель и то, что его не показывают. Остальные поднимаются выше.',
  'No student with that name in your branches.': 'В ваших филиалах нет ученика с таким именем.',
  'Nobody is kept off the board.': 'Из таблицы никто не скрыт.',
  'Kept off by {name}, {when}': 'Скрытие: {name}, {when}',
  'Kept off by {name}': 'Скрытие: {name}',
  'Off the board': 'Не в таблице',
  'On the board': 'В таблице',
  'Let back': 'Вернуть',
  'Keep off': 'Скрыть',

  // Issue reports (Reports.tsx).
  'Answer key looks wrong': 'Похоже, неверный ключ ответа',
  'Typo or wording': 'Опечатка или формулировка',
  'Unclear or ambiguous': 'Неясно или двусмысленно',
  'Image or graph broken': 'Битое изображение или график',
  'Math or formatting': 'Формулы или оформление',
  'A practice set': 'Набор для практики',
  Homework: 'Домашнее задание',
  'A level check': 'Проверка уровня',
  'A competition': 'Соревнование',
  'What students flagged on questions, in a test or in the question bank. Fix the question, then resolve the report.':
    'Что ученики отметили в вопросах, в тесте или в банке вопросов. Исправьте вопрос, затем закройте сообщение.',
  'Which reports': 'Какие сообщения',
  'Open|state': 'Открытые',
  Resolved: 'Решено',
  'Couldn’t change the report': 'Не удалось изменить сообщение',
  'Nothing open. Reports students send from a test or a set of questions show up here.':
    'Открытых нет. Здесь появляются сообщения учеников из теста или набора вопросов.',
  'Nothing resolved yet.': 'Решённых пока нет.',
  'The newest {n} are shown.': 'Показаны последние {n}.',
  'Question bank, {subject}': 'Банк вопросов, {subject}',
  '{title}, version {version}': '{title}, версия {version}',
  'Test removed': 'Тест удалён',
  'A set of questions': 'Набор вопросов',
  Technical: 'Техническая',
  Resolve: 'Отметить решённым',
  Reopen: 'Открыть снова',

  // Mako’s reported answers (MakoReports.tsx).
  'Answers of Mako that students reported in the app. Look at each one, then resolve the report.':
    'Ответы Мако, о которых ученики сообщили в приложении. Посмотрите каждый, затем закройте сообщение.',
  'Wrong answer': 'Неверный ответ',
  'Hard to understand': 'Трудно понять',
  Offensive: 'Обидно',
  'An answer in a conversation': 'Ответ в разговоре',
  'An explanation of a homework mistake': 'Объяснение ошибки в домашнем задании',
  'A hint': 'Подсказка',
  'A new question Mako made': 'Новый вопрос, который составил Мако',
  'Nothing open. Answers students report in the app show up here.': 'Открытых нет. Здесь появляются ответы, о которых ученики сообщают в приложении.',
  'Open the question': 'Открыть вопрос',
  'The student asked': 'Ученик спросил',
  'Mako answered': 'Мако ответил',
  'Show older ones': 'Показать более старые',

  // Term grades entered by hand (TermGrades.tsx).
  'Mid-term and final results of exams sat outside the platform. An exam set here gives its own results. Both count in the grades; students see them on their Rating page, parents in the app.':
    'Промежуточные и итоговые результаты экзаменов, сданных вне платформы. Экзамен, назначенный здесь, даёт свои результаты. И те и другие учитываются в оценках; ученики видят их на странице «Рейтинг», родители в приложении.',
  Term: 'Период',
  'Choose a group to enter its grades.': 'Выберите группу, чтобы ввести оценки.',
  'Nobody is in this group now.': 'Сейчас в группе никого.',
  'Out of': 'Максимум',
  'Awarded on': 'Дата оценки',
  '{n} of {total} entered': 'Введено {n} из {total}',
  Percent: 'Процент',
  Entered: 'Введено',
  'Score of {name}': 'Балл: {name}',
  'awarded {date}': 'оценка от {date}',
  'Not yet': 'Пока нет',
  '{n} score isn’t a number from 0 to {max}.': {
    one: 'В {n} строке балл должен быть числом от 0 до {max}.',
    few: 'В {n} строках балл должен быть числом от 0 до {max}.',
    many: 'В {n} строках балл должен быть числом от 0 до {max}.',
    other: 'В {n} строки балл должен быть числом от 0 до {max}.',
  },
  'An empty score takes a grade away.': 'Если стереть балл, оценка удалится.',
  'Save {n} grade': {
    one: 'Сохранить {n} оценку',
    few: 'Сохранить {n} оценки',
    many: 'Сохранить {n} оценок',
    other: 'Сохранить {n} оценки',
  },

  // HolliHop writes (Writes.tsx).
  'HolliHop writes': 'Отправки в HolliHop',
  'Attendance the app sends to HolliHop after each lesson.': 'Посещаемость, которую приложение отправляет в HolliHop после каждого урока.',
  'Couldn’t load the writes': 'Не удалось загрузить отправки',
  'Dry run: nothing is sent to HolliHop yet': 'Пробный режим: в HolliHop пока ничего не отправляется',
  'Writing switches on after the supervised test lesson. Until then, mark attendance in HolliHop as usual.':
    'Отправка включится после проверочного урока под наблюдением. До тех пор отмечайте посещаемость в HolliHop как обычно.',
  'Show writes': 'Показать отправки',
  'Needs a person': 'Требуют внимания',
  'Couldn’t retry': 'Не удалось повторить',
  Sends: 'Что отправляем',
  'Attended|mark': 'Был',
  'queued {when}': 'в очереди с {when}',
  '{n} attempt': {
    one: '{n} попытка',
    few: '{n} попытки',
    many: '{n} попыток',
    other: '{n} попытки',
  },
  'Nothing needs a person. 🎉': 'Ничего не требует внимания. 🎉',

  // Students without a parent's number (Issues, spec 12.5).
  'No parent’s number': 'Нет номера родителя',
  'Parents’ numbers to fix': 'Номера родителей, которые нужно исправить',
  'HolliHop’s “the system may use this mobile”: yes for {yes} parents’ numbers, no for {no}, not said for {unsaid}. For now messages go to all of them.': 'Отметка HolliHop «система может писать на этот номер»: да у {yes} номеров родителей, нет у {no}, не указано у {unsaid}. Пока сообщения уходят на все номера.',
  'Parents without a number get no SMS or Telegram message when the support teacher marks homework not done, and neither does a number on more than 5 students. Put each parent’s own mobile number in the student’s contact persons in HolliHop.': 'Родители без номера не получат SMS и сообщение в Telegram, когда преподаватель поддержки отметит домашнее задание как не сделанное; не получит и номер, указанный больше чем у 5 учеников. Укажите собственный мобильный номер каждого родителя в контактных лицах ученика в HolliHop.',
  'One parent’s number on many students': 'Один номер родителя у многих учеников',
  'Every student has a parent’s number.': 'У всех учеников есть номер родителя.',

  // The parents' part of the app: the school's phone, teachers without a number (spec 12.7).
  'Couldn’t load the phone': 'Не удалось загрузить телефон',
  'The school’s phone': 'Телефон школы',
  'Parents can call it from the app, on the page with the teachers. Empty: the app shows none.':
    'Родители могут позвонить по нему из приложения, на странице с преподавателями. Если поле пустое, приложение его не показывает.',
  'Save phone': 'Сохранить телефон',
  'Teachers parents can’t call':
    'Преподаватели, которым родители не могут позвонить',
  'Parents see each teacher’s phone number in the app. A number that somebody else at the school has too isn’t shown. If it is the teacher’s all the same, say so here. If not, correct it in HolliHop, or put their own number on the Employees page.':
    'Родители видят в приложении номер телефона каждого преподавателя. Номер, который есть ещё у кого-то в школе, не показывается. Если он всё же преподавателя, отметьте это здесь. Если нет, исправьте его в HolliHop или укажите их собственный номер на странице «Сотрудники».',
  'Parents can call every teacher.':
    'Родители могут позвонить каждому преподавателю.',

  'Only phones and networks used before':
    'Только телефоны и сети, которые уже использовались',
  'On until {when}':
    'Включено до {when}',
  'Switch it on when Telegram says that somebody may be guessing parent codes. Parents who are signed in don’t notice. A new phone can sign in only from a network where parents used the app before, such as the school’s Wi-Fi. It goes off by itself.':
    'Включите, когда в Telegram придёт сообщение, что кто-то, возможно, подбирает коды для родителей. Родители, которые уже вошли, ничего не заметят. С нового телефона можно войти только из сети, где родители уже пользовались приложением, например из Wi-Fi школы. Выключится само.',
  'For how long':
    'На сколько',
  'Switched on by {name}':
    'Включил(а): {name}',
  'the teacher {name}':
    'преподаватель {name}',
  'another teacher':
    'другой преподаватель',
  'the employee {name}':
    'сотрудник {name}',
  'another employee':
    'другой сотрудник',
  'the student {name}':
    'ученик {name}',
  'a student':
    'ученик',
  'a parent of {name}':
    'родитель ученика {name}',
  'a parent':
    'родитель',
  'the web account of {name}':
    'веб-аккаунт: {name}',
  'a web account':
    'веб-аккаунт',
  'Somebody else has it too':
    'Этот номер есть ещё у кого-то',
  'for {n} hour': { one: 'на {n} час', few: 'на {n} часа', many: 'на {n} часов', other: 'на {n} часа' },

  'Is {phone} really {name}’s own number? All parents of their students will see it.':
    '{phone} действительно собственный номер преподавателя {name}? Его увидят все родители учеников.',
  'It is the teacher’s': 'Это его номер',
  'What the office said of numbers:': 'Что администрация сказала о номерах:',
  'Take back':
    'Отменить',
  'Groups without attendance in the app':
    'Группы без посещаемости в приложении',
  'They had lessons in the last {days} days, and nobody took the attendance in the app. Their parents see only the absences set in HolliHop, never that the child came.':
    'За последние {days} дней у них были уроки, но посещаемость в приложении никто не отмечал. Родители видят только пропуски из HolliHop и никогда не видят, что ребёнок пришёл.',
  '{n} of {all} groups with lessons.':
    'Это {n} из {all} групп с уроками.',
  'Absences in HolliHop':
    'Пропуски в HolliHop',
  'Every group with lessons has attendance in the app.':
    'У всех групп с уроками есть посещаемость в приложении.',

  'Not the teacher’s':
    'Не преподавателя',
  'The teacher’s':
    'Преподавателя',
  'It isn’t the teacher’s':
    'Это не его номер',
  'The office said it isn’t theirs':
    'Администрация сказала, что это не его номер',
  'Parents see these, though a student with the teacher’s surname, or that student’s parent, has the number too. Look whether one is really somebody else’s, such as the other parent’s:':
    'Родители видят эти номера, хотя такой же есть у ученика с фамилией преподавателя или у его родителя. Проверьте, не чужой ли это номер, например второго родителя:',
};

export const uz: Dict = {
  'English': 'Ingliz tili',
  'Advanced': 'Yuqori',
  'Pre-SAT': 'Pre-SAT',
  'Foundation': 'Boshlangʻich',
  'All placement departments': 'Barcha boʻlimlar',
  'Below 500': '500 dan past',
  'Without calculator': 'Kalkulyatorsiz',
  'Calculator allowed': 'Kalkulyator bilan',
  'Level Check contacts': 'Daraja testi arizalari',
  'Reload contacts': 'Arizalarni yangilash',
  'Submitted at': 'Yuborilgan vaqt',
  'Student name': 'Oʻquvchi ismi',
  'Contact number': 'Aloqa raqami',
  'Test subject': 'Test fani',
  'Placement result': 'Test natijasi',
  'Awaiting result': 'Natija kutilmoqda',
  'No Level Check contacts yet': 'Hozircha arizalar yoʻq',
  'Newer contacts': 'Yangi arizalar',
  'Older contacts': 'Oldingi arizalar',

  // Admins (Access.tsx).
  'HolliHop teacher {id}': 'HolliHop oʻqituvchisi {id}',
  'HolliHop employee {id}': 'HolliHop xodimi {id}',
  'SATMAKON account, {username}': 'SATMAKON akkaunti, {username}',
  'Your role can’t give this role, or change someone who has it.': 'Rolingiz bu rolni bera olmaydi va bu roldagi kishini oʻzgartira olmaydi.',
  'You can’t change or remove your own access.': 'Oʻz ruxsatingizni oʻzgartirib yoki olib tashlab boʻlmaydi.',
  'HolliHop lists this person as fired.': 'HolliHopda bu kishi ishdan boʻshatilgan deb koʻrsatilgan.',
  'HolliHop (or, for a teacher, SATMAKON) has no one with this id.': 'HolliHopda (oʻqituvchi uchun SATMAKONda) bunday id bilan hech kim yoʻq.',
  'Someone already has this username. Choose another.': 'Bu foydalanuvchi nomi band. Boshqasini tanlang.',
  'A username is 3 to 30 characters: latin letters, digits, “_” or “.”, starting with a letter.':
    'Foydalanuvchi nomi 3 dan 30 tagacha belgi: lotin harflari, raqamlar, «_» yoki «.», boshida harf.',
  'Ask a manager, the CEO or the IT moderator to change who can use the panel.':
    'Paneldan kim foydalanishini oʻzgartirish uchun menejer, CEO yoki IT moderatorga murojaat qiling.',
  'Take away {name}’s access? They’re signed out at once.': '{name} uchun ruxsat olib qoʻyilsinmi? U darhol paneldan chiqariladi.',
  'Take away this person’s access? They’re signed out at once.': 'Bu kishining ruxsati olib qoʻyilsinmi? U darhol paneldan chiqariladi.',
  'Their SATMAKON account is deleted with it.': 'Ruxsat bilan birga uning SATMAKON akkaunti ham oʻchiriladi.',
  'Their password works until they use the new link.': 'Yangi havola ishlatilguncha eski parol ishlaydi.',
  'Make a new setup link for {name}? Any earlier link stops working.': '{name} uchun yangi parol havolasi yaratilsinmi? Oldingi havolalar ishlamay qoladi.',
  'Who can use the panel, and as what. Everyone signs in with their own HolliHop login, or a SATMAKON account if HolliHop doesn’t list them.':
    'Paneldan kim va qaysi rolda foydalana oladi. Har kim oʻz HolliHop logini bilan, HolliHopda boʻlmasa, SATMAKON akkaunti bilan kiradi.',
  People: 'Odamlar',
  'Give access': 'Ruxsat berish',
  'Couldn’t make a new link': 'Yangi havola yaratib boʻlmadi',
  'Couldn’t take the access away': 'Ruxsatni olib qoʻyib boʻlmadi',
  'Last sign-in': 'Oxirgi kirish',
  'Not signed in yet': 'Hali kirmagan',
  '(you)': '(siz)',
  Never: 'Hech qachon',
  'New link': 'Yangi havola',
  'Set on the server': 'Serverda belgilanadi',
  'The CEO or the IT moderator changes this': 'Buni CEO yoki IT moderator oʻzgartiradi',
  'Nobody yet.': 'Hozircha hech kim yoʻq.',
  'Change {name}': '{name}: ruxsatni oʻzgartirish',
  'Change their access': 'Ruxsatni oʻzgartirish',
  'Give someone access': 'Kimgadir ruxsat berish',
  'In HolliHop': 'HolliHopda bor',
  'New SATMAKON account': 'Yangi SATMAKON akkaunti',
  'First name and surname': 'Ism va familiya',
  'Latin letters, digits, “_” or “.”, starting with a letter. They sign in with it.':
    'Lotin harflari, raqamlar, «_» yoki «.», boshida harf. Panelga shu bilan kiradi.',
  'After saving you get a link to send them. It works once, for 48 hours: they choose their own password there.':
    'Saqlagach, unga yuborish uchun havola olasiz. Havola bir martalik va 48 soat ishlaydi: u oʻsha yerda oʻz parolini tanlaydi.',
  'An admin sees only these branches. Every other role sees all of them.': 'Admin faqat shu filiallarni koʻradi. Qolgan rollar hammasini koʻradi.',
  'Make the account': 'Akkaunt yaratish',
  'Choose a role.': 'Rolni tanlang.',
  'Choose at least one branch.': 'Kamida bitta filialni tanlang.',
  Person: 'Kishi',
  'A teacher or HolliHop staff, by name': 'Oʻqituvchi yoki HolliHop xodimi, ism boʻyicha',
  'Given {role} ({branches})': '«{role}» roli berildi ({branches})',
  'Given {role}': '«{role}» roli berildi',
  'Access taken away (was {role}, {branches})': 'Ruxsat olib qoʻyildi (rol «{role}» edi, {branches})',
  'Access taken away (was {role})': 'Ruxsat olib qoʻyildi (rol «{role}» edi)',
  '{from} to {to} ({branches})': '«{from}» oʻrniga «{to}» ({branches})',
  '{from} to {to}|role': '«{from}» oʻrniga «{to}»',
  'Branches changed to {branches}': 'Filiallar oʻzgardi: {branches}',
  'No changes yet.': 'Hozircha oʻzgarishlar yoʻq.',
  'What changed': 'Nima oʻzgardi',
  By: 'Muallif',
  'A SATMAKON account': 'SATMAKON akkaunti',
  'On the server': 'Serverda',
  'Waiting for a password': 'Parol kutilmoqda',
  'Link expired': 'Havola muddati tugagan',
  'link works until {when}': 'havola {when} gacha ishlaydi',
  'make a new link': 'yangi havola yarating',
  'Send this link to {name}': 'Havolani yuboring: {name}',
  'It works once, until {when}. Whoever opens it sets the password, so send it to {name} alone, in a private message. Then they sign in with “SATMAKON account”, username {username}. This page won’t show the link again.':
    'U bir marta, {when} gacha ishlaydi. Kim ochsa, oʻsha parolni oʻrnatadi, shuning uchun uni shaxsiy xabarda faqat {name} oʻziga yuboring. Keyin «SATMAKON akkaunti» orqali kiradi, foydalanuvchi nomi {username}. Bu sahifa havolani boshqa koʻrsatmaydi.',
  'Setup link': 'Parol havolasi',
  Copied: 'Nusxalandi',
  Copy: 'Nusxalash',

  // Who uses the platform (Activity.tsx).
  'Who uses the platform': 'Platformadan kim foydalanadi',
  'Different people who signed in and used it, the whole school. Counted since this report was switched on; nothing earlier is known.':
    'Platformaga kirib foydalangan odamlar soni, har kim bir marta, butun maktab boʻyicha. Hisobot yoqilgandan beri sanaladi; undan oldingisi nomaʼlum.',
  'Couldn’t load the report': 'Hisobotni yuklab boʻlmadi',
  'Last 15 days': 'Oxirgi 15 kun',
  'Last 30 days': 'Oxirgi 30 kun',
  'Families: a parent counts by their child': 'Oilalar: ota-ona farzandi boʻyicha sanaladi',

  // Arena moderation (Arena.tsx). Players’ messages and the check’s reasons stay as written.
  Rude: 'Qoʻpollik',
  Cheating: 'Gʻirromlik',
  Spam: 'Spam',
  'Their name': 'Oʻyinchi ismi',
  'Something else': 'Boshqa narsa',
  Insult: 'Haqorat',
  Harassment: 'Tazyiq',
  Hate: 'Nafrat',
  Sexual: 'Shahvoniy mazmun',
  'Violence or threats': 'Zoʻravonlik yoki tahdid',
  'Self-harm': 'Oʻziga zarar',
  Swearing: 'Soʻkinish',
  'Drugs, alcohol or betting': 'Giyohvand moddalar, alkogol yoki pul tikish',
  'Spam or advertising': 'Spam yoki reklama',
  'Contact details': 'Kontaktlar',
  'Leaked answers': 'Javoblarni tarqatish',
  'Pretends to be staff': 'Oʻzini xodim deb koʻrsatadi',
  Other: 'Boshqa',
  'Global chat': 'Umumiy chat',
  'A match’s chat': 'Bellashuv chati',
  'A direct chat': 'Shaxsiy chat',
  'Open reports': 'Ochiq shikoyatlar',
  Closed: 'Yopilgan',
  'Taken down': 'Olib tashlangan',
  Muted: 'Cheklanganlar',
  'Students’ reports from the Arena, what the automatic check made of them, the chat messages it took down, and who can’t write for now. Anything it did can be undone.':
    'Oʻquvchilarning Arenadagi shikoyatlari, avtomatik tekshiruv ular haqida nima degani, u olib tashlagan chat xabarlari va hozircha kim yoza olmasligi. U qilgan har qanday ishni bekor qilish mumkin.',
  'The automatic check is on, with {model}. Chat messages reach others once it passes them; names, cup names and shared decks are checked too.':
    'Avtomatik tekshiruv yoqilgan, model {model}. Chat xabarlari u oʻtkazgach boshqalarga koʻrinadi; ismlar, kubok nomlari va ulashilgan lugʻat toʻplamlari ham tekshiriladi.',
  'The automatic check is off': 'Avtomatik tekshiruv oʻchirilgan',
  'Nothing students write is checked, and reports wait here for a person. It turns on when {key} is set on the server ({doc}).':
    'Oʻquvchilar yozganlari tekshirilmaydi, shikoyatlarni esa bu yerda odam koʻrib chiqadi. Serverda {key} oʻrnatilganda yoqiladi ({doc}).',
  'Being checked': 'Tekshirilmoqda',
  'Not for the check: a person decides on cheating.': 'Tekshiruv uchun emas: gʻirromlik haqida odam qaror qiladi.',
  'Waiting for a person': 'Odam qarashini kutmoqda',
  'Not checked: its writer doesn’t let the AI read it. Please look at it yourself.': 'Tekshirilmagan: muallifi buni AI oʻqishiga ruxsat bermagan. Iltimos, oʻzingiz koʻrib chiqing.',
  'Cup name': 'Kubok nomi',
  'Word deck': 'Soʻzlar toʻplami',
  'Couldn’t load the texts': 'Matnlarni yuklab boʻlmadi',
  'Some people don’t let the AI read what they write. Their new names, cup names and shared decks wait here, and other people see them once you accept them.':
    'Baʼzilar yozganlarini AI oʻqishiga ruxsat bermaydi. Ularning yangi ismlari, kubok nomlari va umumiy soʻz toʻplamlari shu yerda kutadi: siz qabul qilganingizdan keyin boshqalar koʻradi.',
  'Nothing is waiting.': 'Kutayotgan narsa yoʻq.',
  Text: 'Matn',
  'Accept|text': 'Qabul qilish',
  'Refuse|text': 'Rad etish',
  'Already taken down.': 'Allaqachon olib tashlangan.',
  'Took the message down.': 'Xabar olib tashlandi.',
  'Renamed the cup (was “{name}”) and unlisted it.': 'Kubok nomi oʻzgartirildi (avval «{name}» edi) va roʻyxatdan yashirildi.',
  'Undone by the office.': 'Maʼmuriyat bekor qildi.',
  'Couldn’t check': 'Tekshirib boʻlmadi',
  'Looks fine': 'Hammasi joyida',
  '(deleted)': '(oʻchirilgan)',
  'Someone gone': 'Oʻchirilgan oʻyinchi',
  'Taken down by the office': 'Maʼmuriyat olib tashlagan',
  'Shown as {username}': '{username} sifatida koʻrinadi',
  'teacher {id}': 'oʻqituvchi {id}',
  'student {id}': 'oʻquvchi {id}',
  'Cup “{name}”': '«{name}» kubogi',
  'Code {code}, listed': 'Kod {code}, roʻyxatda',
  'Code {code}, unlisted': 'Kod {code}, roʻyxatda yoʻq',
  Gone: 'Oʻchirilgan',
  'Couldn’t load the reports': 'Murojaatlarni yuklab boʻlmadi',
  'Nothing closed yet.': 'Hozircha yopilganlar yoʻq.',
  'Nothing open. Reports students send from the Arena show up here; the check closes the clear ones itself.':
    'Ochiqlari yoʻq. Oʻquvchilarning Arenadan yuborgan shikoyatlari shu yerda chiqadi; aniqlarini tekshiruvning oʻzi yopadi.',
  'Couldn’t change it': 'Oʻzgartirib boʻlmadi',
  'Sent|when': 'Yuborilgan',
  About: 'Nima haqida',
  Report: 'Shikoyat',
  'The check': 'Tekshiruv',
  'by {name}|reporter': 'Yuborgan: {name}',
  'by someone gone': 'Yuborgan kishi oʻchirilgan',
  'Take down': 'Olib tashlash',
  'Couldn’t load the messages': 'Xabarlarni yuklab boʻlmadi',
  'Nothing taken down in the last two weeks.': 'Oxirgi ikki haftada hech narsa olib tashlanmagan.',
  'A message suggests a student may hurt themselves': 'Bir xabarga koʻra, oʻquvchi oʻziga zarar yetkazishi mumkin',
  '{n} message suggests a student may hurt themselves': '{n} ta xabarga koʻra, oʻquvchi oʻziga zarar yetkazishi mumkin',
  'They are marked Self-harm below. Please make sure someone at the school checks on the student today.':
    'Quyida ular «Oʻziga zarar» deb belgilangan. Iltimos, bugun maktabda kimdir oʻquvchidan xabar olishiga ishonch hosil qiling.',
  'Couldn’t put it back': 'Qaytarib boʻlmadi',
  Writer: 'Muallif',
  Message: 'Xabar',
  Why: 'Sabab',
  '{where}, written {when}': '{where}, yozilgan: {when}',
  'By the office': 'Maʼmuriyat olib tashlagan',
  'By the check': 'Tekshiruv olib tashlagan',
  'Put back': 'Qaytarish',
  'Couldn’t load who is muted': 'Cheklanganlar roʻyxatini yuklab boʻlmadi',
  'Nobody is muted. Three messages taken down in a day mute a player for an hour, five for a day.':
    'Hech kim cheklanmagan. Bir kunda olib tashlangan uchta xabar oʻyinchini bir soatga, beshtasi bir kunga yozishdan mahrum qiladi.',
  'Couldn’t lift it': 'Cheklovni olib boʻlmadi',
  Player: 'Oʻyinchi',
  'Can write again': 'Yana yoza oladi',
  Lift: 'Cheklovni olish',

  // Teacher corrections (Corrections.tsx).
  'Not scanned': 'Skanerlanmagan',
  'Marks teachers changed by hand, for lessons in the period.': 'Oʻqituvchilar qoʻlda oʻzgartirgan belgilar, tanlangan davrdagi darslar boʻyicha.',
  'to|date': 'qachongacha',
  'Students who were absent or hadn’t scanned, marked present or late by the teacher':
    'Kelmagan yoki skanerlamagan, lekin oʻqituvchi kelgan yoki kechikkan deb belgilagan oʻquvchilar',
  'Made present': 'Kelgan deb belgilangan',
  'All corrections': 'Barcha tuzatishlar',
  'Lessons corrected': 'Tuzatilgan darslar',
  'Lessons taken': 'Oʻtilgan darslar',
  'No teacher changed a mark in this period.': 'Bu davrda oʻqituvchilar belgilarni oʻzgartirmagan.',
  'Changes by {name}': '{name} oʻzgartirishlari',
  'All changes, newest first': 'Barcha oʻzgarishlar, avval yangilari',
  'Show everyone’s': 'Hammasini koʻrsatish',
  Lesson: 'Dars',
  'No changes.': 'Oʻzgarishlar yoʻq.',
  'Showing the newest {n}. Narrow the dates to see older ones.': 'Eng yangi {n} tasi koʻrsatilgan. Eskilarini koʻrish uchun sanalarni toraytiring.',

  // HolliHop issues (Issues.tsx).
  'No phone number': 'Telefon raqami yoʻq',
  'Phone number isn’t valid': 'Telefon raqami notoʻgʻri',
  'Phone number shared': 'Raqam bir nechta kishida',
  'Phone number of a web account': 'Veb-akkaunt raqami',
  'Phone number of a support teacher’s account': 'Qoʻshimcha yordam oʻqituvchisi akkauntining raqami',
  'Teacher fired': 'Oʻqituvchi ishdan boʻshatilgan',
  'Lessons are still scheduled, but the only teacher on the schedule is fired.':
    'Darslar hali jadvalda, lekin jadvaldagi yagona oʻqituvchi ishdan boʻshatilgan.',
  'Put the new teacher on the schedule, or close the group.': 'Jadvalga yangi oʻqituvchini qoʻying yoki guruhni yoping.',
  'Lessons are scheduled, but no teacher is on the schedule.': 'Darslar jadvalda bor, lekin jadvalda oʻqituvchi yoʻq.',
  'Add the teacher to the schedule, or close the group.': 'Oʻqituvchini jadvalga qoʻshing yoki guruhni yoping.',
  'No students': 'Oʻquvchilar yoʻq',
  'Nobody is on the list; the last lesson anyone attended was {date}.': 'Roʻyxatda hech kim yoʻq; kimdir kelgan oxirgi dars {date} kuni boʻlgan.',
  'Nobody is on the list, and the group isn’t new.': 'Roʻyxatda hech kim yoʻq va guruh yangi emas.',
  'If it has finished, end its schedule in HolliHop. If not, add its students.':
    'Agar guruh tugagan boʻlsa, HolliHopda jadvalini yakunlang. Aks holda oʻquvchilarini qoʻshing.',
  'Its Google, Telegram and email sign-ins and its photo move to the teacher {who}. Its student work (practice, vocabulary, roadmap) is deleted: a teacher has none.':
    'Google, Telegram va email orqali kirish usullari hamda surati oʻqituvchi {who} akkauntiga oʻtadi. Oʻquvchi ishlari (mashqlar, lugʻat, yoʻl xaritasi) oʻchiriladi: oʻqituvchida ular boʻlmaydi.',
  'Its sign-ins, photo and everything it did (practice, vocabulary, roadmap) move to the student {who}.':
    'Uning kirish usullari, surati va unda qilingan hamma narsa (mashqlar, lugʻat, yoʻl xaritasi) oʻquvchi {who} akkauntiga oʻtadi.',
  'Merge the web account with {phone} into {who}?': '{phone} raqamli veb-akkaunt {who} akkauntiga birlashtirilsinmi?',
  'The web account is removed and {phone} signs {who} in from now on (with their own password, or the last 4 digits of the number if they never set one).':
    'Veb-akkaunt oʻchiriladi va bundan buyon {phone} raqami bilan {who} kiradi (oʻz paroli bilan yoki parol oʻrnatmagan boʻlsa, raqamning oxirgi 4 ta raqami bilan).',
  'Only if they are the same person.': 'Faqat ikkalasi bitta odam boʻlsa.',
  'HolliHop issues': 'HolliHopdagi muammolar',
  'Fix these in HolliHop; they clear here after the next sync, within 15 minutes.':
    'Bularni HolliHopda tuzating; keyingi sinxronlashdan soʻng, 15 daqiqa ichida bu yerdan yoʻqoladi.',
  'Not merged': 'Birlashtirilmadi',
  'Merged. The number signs them in now.': 'Birlashtirildi. Endi shu raqam bilan kiradi.',
  'Couldn’t load the issues': 'Muammolarni yuklab boʻlmadi',
  'Groups to fix': 'Tuzatiladigan guruhlar',
  'Groups with lessons still scheduled that nobody can take attendance for. They’re left out of {lessons}. Most are finished groups whose schedule was never closed.':
    'Jadvalda hali darslari bor, lekin davomatni hech kim belgilay olmaydigan guruhlar. Ular {lessons} boʻlimida koʻrsatilmaydi. Koʻpi jadvali yopilmagan tugagan guruhlar.',
  Problem: 'Muammo',
  'What to do': 'Nima qilish kerak',
  'Next lesson': 'Keyingi dars',
  Individual: 'Yakka tartibda',
  'since {date}': '{date} dan beri',
  'Every group with lessons has a teacher and students.': 'Darsi bor har bir guruhda oʻqituvchi va oʻquvchilar bor.',
  'People who can’t sign in': 'Kira olmaydiganlar',
  'Students and teachers whose phone number in HolliHop is missing, invalid, or shared with someone else.':
    'HolliHopda telefon raqami yoʻq, notoʻgʻri yoki boshqa kishi bilan bir xil boʻlgan oʻquvchilar va oʻqituvchilar.',
  'Phone in HolliHop': 'HolliHopdagi telefon',
  Since: 'Qachondan beri',
  'Student, HolliHop id {id}': 'Oʻquvchi, HolliHop id {id}',
  'Teacher, HolliHop id {id}': 'Oʻqituvchi, HolliHop id {id}',
  'Merging…': 'Birlashtirilmoqda…',
  'Same person: merge accounts': 'Bir odam: akkauntlarni birlashtirish',
  'Everyone’s phone number is fine.': 'Hammaning telefon raqami joyida.',

  // Lessons of a day (Lessons.tsx) and one lesson (Session.tsx).
  'Taken|attendance': 'Belgilangan',
  'In progress': 'Davom etmoqda',
  'Not taken': 'Belgilanmagan',
  Upcoming: 'Oldinda',
  'Lessons and their attendance': 'Darslar va davomat',
  'Previous day': 'Oldingi kun',
  'Next day': 'Keyingi kun',
  'Couldn’t load the lessons': 'Darslarni yuklab boʻlmadi',
  'No lessons on this day in HolliHop.': 'HolliHopda bu kunda dars yoʻq.',
  'Attendance taken': 'Davomat belgilangan',
  'Attended ({n} late)': 'Kelganlar ({n} tasi kechikkan)',
  Attended: 'Kelganlar',
  '{group}: open attendance': '{group}: davomatni ochish',
  '{n}/{total} attended': '{n}/{total} kelgan',
  '{n} late': '{n} ta kechikkan',
  '{n} absent': '{n} ta kelmagan',
  '“Not taken”: the teacher didn’t start attendance in the app. Mark that lesson in HolliHop.':
    '«Belgilanmagan»: oʻqituvchi ilovada davomatni boshlamagan. Bu darsni HolliHopda belgilang.',
  'Groups with no teacher, or finished groups still on HolliHop’s schedule, aren’t listed here: see {link}.':
    'Oʻqituvchisiz guruhlar va HolliHop jadvalida qolgan tugagan guruhlar bu yerda koʻrsatilmaydi: {link} boʻlimiga qarang.',
  'not scanned': 'skanerlanmagan',
  present: 'kelgan',
  late: 'kechikkan',
  absent: 'kelmagan',
  'No such lesson': 'Bunday dars yoʻq',
  'It doesn’t exist, or it’s in a branch you don’t have access to.': 'U mavjud emas yoki sizga ruxsat berilmagan filialda.',
  'Finished|lesson': 'Yakunlangan',
  'Started by {name} at {time}.': '{name} davomatni {time} da boshlagan.',
  'Finished automatically at {time}.': 'Avtomatik ravishda {time} da yakunlangan.',
  'Finished by the teacher at {time}.': 'Oʻqituvchi {time} da yakunlagan.',
  'Late means scanned after {time}.': 'Kechikish: {time} dan keyin skanerlash.',
  'Couldn’t change the mark': 'Belgini oʻzgartirib boʻlmadi',
  Mark: 'Belgi',
  How: 'Qanday',
  'Mark for {name}': '{name} belgisi',
  'No students on this lesson’s list.': 'Bu dars roʻyxatida oʻquvchi yoʻq.',
  'Your corrections are saved with your name and sent to HolliHop; the teacher can’t change them back. Billing isn’t touched here: an absence stays billed unless you unbill it in HolliHop.':
    'Tuzatishlaringiz ismingiz bilan saqlanadi va HolliHopga yuboriladi; oʻqituvchi ularni qaytara olmaydi. Toʻlovga bu yerda tegilmaydi: qoldirilgan dars uchun toʻlov HolliHopda olib tashlamaguningizcha saqlanib qoladi.',
  'Scanned at {time}': '{time} da skanerlangan',
  Scanned: 'Skanerlangan',
  'Marked by the teacher': 'Oʻqituvchi belgilagan',
  'Corrected by the office': 'Maʼmuriyat tuzatgan',
  'Didn’t scan': 'Skanerlamagan',
  'Waiting for a scan': 'Skanerlash kutilmoqda',
  '{n} change': '{n} ta oʻzgarish',
  'Nothing yet.': 'Hozircha hech narsa.',
  '{name} scanned: {mark}': '{name} skanerladi: {mark}',
  '{name} didn’t scan: {mark} when attendance finished': '{name} skanerlamadi: davomat yakunlanganda {mark}',
  'by {name} (office)': '{name} (maʼmuriyat)',
  'by {name} (teacher)': '{name} (oʻqituvchi)',
  unknown: 'nomaʼlum',

  // Parents (Parents.tsx).
  '{when}, written in Uzbek': '{when}, oʻzbek tilida',
  '{when}, written in Russian': '{when}, rus tilida',
  'Parents follow their child in the app with the child’s 5-digit parent code: lessons, homework, grades and the teachers’ phone numbers, read only. Students find their code in the app’s Profile.':
    'Ota-onalar farzandini ilovada uning 5 xonali ota-ona kodi orqali kuzatadi: darslar, uy vazifalari, baholar va oʻqituvchilarning telefon raqamlari, faqat koʻrish uchun. Oʻquvchilar kodini ilovadagi Profil boʻlimida topadi.',
  'Show reports': 'Murojaatlarni koʻrsatish',
  'To answer': 'Javob kutmoqda',
  Handled: 'Koʻrib chiqilgan',
  'No reports to answer. 🎉': 'Javobsiz murojaatlar yoʻq. 🎉',
  'No handled reports yet.': 'Hozircha koʻrib chiqilgan murojaatlar yoʻq.',
  'Handled by {name}, {when}': '{name} koʻrib chiqqan, {when}',
  'Answer: {reply}': 'Javob: {reply}',
  'Answer the parent sees in the app (optional, in their language)': 'Ota-ona ilovada koʻradigan javob (ixtiyoriy, uning tilida)',
  'Mark handled': 'Koʻrib chiqildi deb belgilash',
  'Find a parent code': 'Ota-ona kodini topish',
  'For a parent who asks the office. Give the code only to the student’s own parent: it shows where the child is and when, and their grades.':
    'Maʼmuriyatga murojaat qilgan ota-ona uchun. Kodni faqat oʻquvchining oʻz ota-onasiga bering: u bolaning qayerda va qachon ekanini va baholarini koʻrsatadi.',
  'Student’s name': 'Oʻquvchi ismi',
  'Couldn’t search': 'Qidirib boʻlmadi',
  'No current student of your branches by that name.': 'Filiallaringizda bunday ismli joriy oʻquvchi yoʻq.',
  Classes: 'Guruhlar',
  'Parent code': 'Ota-ona kodi',

  // Lesson calendars (RatingCalendars.tsx).
  'Must be rated': 'Baholash majburiy',
  'Not required': 'Majburiy emas',
  'Which groups’ lessons must be rated. Lesson days come from HolliHop’s schedule; cancel a day or add a lesson here.':
    'Qaysi guruhlarning darslari baholanishi kerak. Dars kunlari HolliHop jadvalidan olinadi; bu yerda kunni bekor qilish yoki dars qoʻshish mumkin.',
  'Group or teacher': 'Guruh yoki oʻqituvchi',
  'Which groups': 'Qaysi guruhlar',
  'Switch on {n} group? Their students will have to be rated every week, and missed ratings are fined.':
    '{n} ta guruh yoqilsinmi? Ularning oʻquvchilari har hafta baholanishi kerak boʻladi, qoʻyilmagan baholar uchun jarima solinadi.',
  'Switch on the {n} group shown': 'Koʻrsatilgan {n} ta guruhni yoqish',
  'Lesson days': 'Dars kunlari',
  'This week’s lessons after the changes. The ones in bold must be rated when the group is switched on.':
    'Oʻzgarishlar hisobga olingan shu haftaning darslari. Qalin yozilganlari guruh yoqilganda baholanishi kerak.',
  'This week': 'Shu hafta',
  'Nobody on the schedule': 'Jadvalda hech kim yoʻq',
  None: 'Yoʻq',
  'No lessons': 'Darslar yoʻq',
  'Change a day': 'Kunni oʻzgartirish',
  '{group}: lessons must be rated': '{group}: darslar baholanishi kerak',
  'Last switched by {name}': 'Oxirgi marta oʻzgartirgan: {name}',
  'No groups with lessons in these branches.': 'Bu filiallarda darsi bor guruhlar yoʻq.',
  'No groups match.': 'Mos guruhlar yoʻq.',
  'No lesson': 'Dars yoʻq',
  'Extra lesson': 'Qoʻshimcha dars',
  'No reason given': 'Sabab koʻrsatilmagan',
  'Take back the change of {date}': '{date} dagi oʻzgarishni bekor qilish',
  'Take this change back': 'Bu oʻzgarishni bekor qilish',
  'What changes': 'Nima oʻzgaradi',
  'No lesson that day': 'Bu kunda dars yoʻq',
  'An extra lesson': 'Qoʻshimcha dars',
  'Why (a holiday, a make-up lesson…)': 'Sababi (bayram, qoldirilgan darsni oʻtish…)',
  Reason: 'Sabab',
  'Save the change': 'Oʻzgarishni saqlash',
  'Today and later days only. A past lesson that shouldn’t have counted: waive its fines under Missed ratings.':
    'Faqat bugun va keyingi kunlar. Hisoblanmasligi kerak boʻlgan oʻtgan dars jarimalarini «Baholanmagan darslar» boʻlimida kechiring.',

  // Weekly ratings (RatingWeeks.tsx, RatingSettings.tsx).
  'From {date} each student of a group that is switched on is rated once a week; single lessons needn’t be. A week with every lesson cancelled needs nothing.':
    '{date} sanasidan boshlab yoqilgan guruhda har bir oʻquvchi haftada bir marta baholanadi, har bir dars uchun emas. Haftaning hamma darsi bekor qilingan boʻlsa, baholash kerak emas.',
  'By week and day': 'Hafta va kunlar boʻyicha',
  'Week or day': 'Hafta yoki kun',
  'Lesson or week': 'Dars yoki hafta',
  'On since {date}': 'Boshlangan: {date}',
  'Begins on {date}': 'Boshlanadi: {date}',
  'A teacher rates each student of a group once a week, 0 to 5, by Sunday 23:59, instead of lesson by lesson. A rating of a single lesson counts for its week too.':
    'Oʻqituvchi guruhdagi har bir oʻquvchini har dars emas, haftada bir marta, 0 dan 5 gacha, yakshanba 23:59 gacha baholaydi. Bitta dars uchun qoʻyilgan baho ham oʻsha hafta uchun hisoblanadi.',
  'Only groups that are switched on under Lesson calendars must be rated. Each student missed is one fine of {amount} soʻm a week.':
    'Faqat «Dars taqvimlari» boʻlimida yoqilgan guruhlarni baholash shart. Baholanmagan har bir oʻquvchi uchun haftasiga bitta jarima, {amount} soʻm.',
  'Nobody is fined for a week without lessons, for a student who was absent from every lesson or who joined on the day of the last one.':
    'Darssiz hafta uchun, haftaning hamma darsiga kelmagan yoki guruhga oxirgi dars kuni qoʻshilgan oʻquvchi uchun jarima yoʻq.',
  'A week is counted on Monday at 12:00, so ratings from a phone that had no connection can still come. Extra days move that too.':
    'Hafta dushanba kuni soat 12:00 da hisoblanadi, shunda aloqasi boʻlmagan telefondagi baholar ham yetib keladi. Qoʻshimcha kunlar bu vaqtni ham suradi.',
  'The weeks before the Monday you choose stay as they are, with the rules of today.':
    'Siz tanlagan dushanbagacha boʻlgan haftalar oʻz holicha, bugungi qoidalar boʻyicha qoladi.',
  'It has begun, so the day can’t be changed any more. To stop asking a group for ratings, switch it off under Lesson calendars.':
    'Haftalik baholash boshlangan, shuning uchun kunni endi oʻzgartirib boʻlmaydi. Guruhni baholash shart boʻlmasligi uchun uni «Dars taqvimlari» boʻlimida oʻchiring.',
  'Begin weekly ratings on Monday, {date}? You can change it until then, not after.':
    'Haftalik baholash dushanba, {date} kuni boshlansinmi? Buni shu kungacha oʻzgartirish mumkin, keyin emas.',
  'Begin on Monday': 'Dushanbadan boshlash',
  'Change the day': 'Kunni almashtirish',
  'Set the day': 'Kunni belgilash',
  'Don’t begin': 'Boshlamaslik',
  'First make sure that the teachers have the new version of the app: only it can rate a week.':
    'Avval oʻqituvchilarda ilovaning yangi versiyasi borligiga ishonch hosil qiling: haftani faqat oʻsha versiyada baholash mumkin.',
  Missing: 'Yetishmaydi',
  '{week}, this week': '{week}, shu hafta',
  'The week before': 'Oldingi hafta',
  'The week after': 'Keyingi hafta',
  'Couldn’t load the week': 'Haftani yuklab boʻlmadi',
  'This week is rated by lesson': 'Bu hafta darslar boʻyicha baholanadi',
  'Weekly ratings begin on Monday, {date}.': 'Haftalik baholash dushanba, {date} kuni boshlanadi.',
  'No Monday is set yet for weekly ratings to begin.': 'Haftalik baholash qaysi dushanbadan boshlanishi hali belgilanmagan.',
  'Open the rules': 'Qoidalarni ochish',
  'This week has closed. Ratings on their way are taken until {when}; what is missing then becomes a fine.':
    'Bu hafta yopilgan. Yoʻldagi baholar {when} gacha qabul qilinadi; shunda ham yetishmaganlari jarimaga aylanadi.',
  'This week is closed.': 'Bu hafta yopilgan.',
  'Teachers can rate this week until {date}, 23:59. What is missing becomes a fine on {when}.':
    'Oʻqituvchilar bu haftani {date}, 23:59 gacha baholashi mumkin. Yetishmaganlari jarimaga aylanadi: {when}.',
  'Nothing is due this week. Switch groups on under Lesson calendars.':
    'Bu hafta baholash shart boʻlgan guruh yoʻq. Guruhlarni «Dars taqvimlari» boʻlimida yoqing.',
  '{name}’s groups': '{name}: guruhlar',
  Rated: 'Baholangan',
  'Students not rated': 'Baholanmagan oʻquvchilar',
  'Nobody is missing.': 'Hamma baholangan.',
  'Waive a fine under Missed ratings': 'Jarimani «Baholanmagan darslar» boʻlimida kechirish',
  '{rated} of {students}': '{students} tadan {rated} tasi',
  'All rated': 'Hammasi baholangan',
  'Nothing due': 'Shart emas',

  'Switch on {n} group? Their first lessons of each week will have to be rated, and missed ratings are fined.':
    '{n} ta guruh yoqilsinmi? Har haftaning birinchi darslari baholanishi kerak boʻladi, baholanmaganlari uchun jarima solinadi.',
  '{n} group is switched on. Each student missed in a week will be a fine of {amount} soʻm.':
    '{n} ta guruh yoqilgan. Haftada baholanmagan har bir oʻquvchi uchun {amount} soʻm jarima solinadi.',
  'A holiday week: mark it as off under Weekly ratings, for a branch or the whole school, until it is counted. When the platform can’t be sure what happened (HolliHop’s lesson days weren’t read, or it was down on Sunday evening), the week isn’t counted and nobody is fined.':
    'Bayram haftasi: uni «Haftalik baholar» boʻlimida filial yoki butun maktab uchun, hisoblanguncha dam olish haftasi deb belgilang. Platforma haftada nima boʻlganini aniq bilmasa (HolliHopdagi dars kunlari oʻqilmagan yoki yakshanba kechqurun u ishlamagan boʻlsa), hafta hisoblanmaydi va hech kimga jarima solinmaydi.',
  'This week was not counted.': 'Bu hafta hisoblanmagan.',
  'The office marked this week as off. Nothing is due in it, and nobody is fined.':
    'Ofis bu haftani dam olish haftasi deb belgilagan. Uni baholash shart emas, jarima yoʻq.',
  'HolliHop’s lesson days of this week weren’t read, so it isn’t known which lessons were held. Nothing is due in it, and nobody is fined.':
    'Bu haftaning HolliHopdagi dars kunlari oʻqilmagan, shuning uchun qaysi darslar boʻlgani nomaʼlum. Uni baholash shart emas, jarima yoʻq.',
  'The platform was down in the last hours of this week, so it isn’t counted and nobody is fined.':
    'Bu haftaning oxirgi soatlarida platforma ishlamagan, shuning uchun hafta hisoblanmaydi va jarima yoʻq.',
  'A week off': 'Dam olish haftasi',
  'Lesson days not known': 'Dars kunlari nomaʼlum',
  'Not counted': 'Hisoblanmaydi',
  'Not counted: it isn’t known who taught the lessons':
    'Hisoblanmaydi: darslarni kim oʻtgani nomaʼlum',
  'This week isn’t counted': 'Bu hafta hisoblanmaydi',
  'This week was not counted': 'Bu hafta hisoblanmagan',
  'Reason: {reason}': 'Sabab: {reason}',
  'Week off': 'Dam olish haftasi',
  'Mark this week as off': 'Haftani dam olish deb belgilash',
  'A holiday? Mark the week as off for a branch or the whole school until it is counted ({when}): then nobody is asked or fined.':
    'Bayrammi? Haftani hisoblanguncha ({when}) filial yoki butun maktab uchun dam olish deb belgilang: shunda hech kimdan baholash soʻralmaydi va jarima boʻlmaydi.',
  'The whole school': 'Butun maktab',
  'Take this back': 'Bekor qilish',
  'For whom': 'Kim uchun',
  'Why (New Year, a holiday…)': 'Sababi (Yangi yil, bayram…)',
  'Mark as off': 'Belgilash',

  'Only the main teacher pays a week’s fines: the one with the most of the group’s lessons that week. A substitute owes nothing; teachers with equally many lessons share them.':
    'Hafta uchun jarimani faqat asosiy oʻqituvchi toʻlaydi: oʻsha hafta guruh darslarini eng koʻp oʻtgan oʻqituvchi. Oʻrniga kirgan oʻqituvchi hech narsa toʻlamaydi; darslar soni teng boʻlsa, jarima boʻlinadi.',
  'This week is waiting to be counted':
    'Bu hafta hisoblanishini kutmoqda',
  'HolliHop’s lesson days haven’t been read since the week ended. It is counted as soon as they are; if not by {when}, it isn’t counted and nobody is fined.':
    'Hafta tugaganidan beri HolliHopdagi dars kunlari oʻqilmagan. Ular oʻqilishi bilan hafta hisoblanadi. {when} gacha oʻqilmasa, hafta hisoblanmaydi va jarima boʻlmaydi.',
  'The week has closed. When it is marked, its missing ratings are not fined.':
    'Hafta yopilgan. Belgilansa, yetishmagan baholar uchun jarima boʻlmaydi.',
  'While it is marked, teachers aren’t asked to rate this week, and nobody is fined for it. They still can rate it. If you take the mark back less than a day before the week closes, or later, nobody is fined for it either.':
    'Hafta belgilangan paytda oʻqituvchilardan uni baholash soʻralmaydi va jarima boʻlmaydi. Baholash esa mumkin. Belgi hafta yopilishiga bir kundan kam qolganda yoki undan keyin olib tashlansa, bu hafta uchun baribir jarima boʻlmaydi.',
  'The week stays off here: the other mark covers it too.':
    'Bu yerda hafta dam olish haftasi boʻlib qoladi: unga boshqa belgi ham taalluqli.',
  'The week isn’t counted all the same.':
    'Hafta baribir hisoblanmaydi.',
  'The week is counted as if it had never been marked. No rating is missing, so there will be no fine.':
    'Hafta hech belgilanmagandek hisoblanadi. Hamma baholar bor, shuning uchun jarima boʻlmaydi.',
  'Take it back':
    'Belgini olib tashlash',
  'For whom?':
    'Kim uchun?',
  '{when}: {name} marked it as off ({whose}): {reason}':
    '{when}: {name} dam olish deb belgiladi ({whose}): {reason}',
  '{when}: {name} took the mark back ({whose}): {reason}':
    '{when}: {name} belgini olib tashladi ({whose}): {reason}',
  'The week is counted as if it had never been marked. It has closed: nobody can rate it any more, and {n} missing rating becomes a fine on {when}.':
    'Hafta hech belgilanmagandek hisoblanadi. U yopilgan: endi uni baholab boʻlmaydi, {n} ta yetishmagan baho jarimaga aylanadi ({when}).',
  'The week is counted as if it had never been marked. It has closed: nobody can rate it any more, and {n} missing rating becomes a fine within minutes.':
    'Hafta hech belgilanmagandek hisoblanadi. U yopilgan: endi uni baholab boʻlmaydi, {n} ta yetishmagan baho bir necha daqiqada jarimaga aylanadi.',

  'The week hasn’t begun: it is then a week like any other.':
    'Hafta hali boshlanmagan: u oddiy hafta boʻladi.',
  'The week is then counted, and its teachers get a message now that they can rate it until {date}, 23:59. Nobody is fined for it: they were told it was a week off, and less than a day is left.':
    'Hafta hisoblanadi va oʻqituvchilarga hozir xabar boradi: uni {date}, 23:59 gacha baholash mumkin. Bu hafta uchun jarima boʻlmaydi: ularga dam olish haftasi deyilgan edi, endi esa bir kundan kam vaqt qoldi.',
  'Everything is due again from now on. The teachers get a message now that they can rate the week until {date}, 23:59; what is missing becomes a fine on {when}.':
    'Shu paytdan boshlab haftani yana baholash shart. Oʻqituvchilarga hozir xabar boradi: buni {date}, 23:59 gacha qilish mumkin; yetishmaganlari jarimaga aylanadi ({when}).',
  'No fines: the teachers were told it was a week off':
    'Jarimasiz: oʻqituvchilarga dam olish haftasi deyilgan edi',
  'The week is then counted for the figures only: {n} rating is missing. Nobody is fined, because the teachers were told it was a week off when they could still rate it.':
    'Hafta faqat koʻrsatkichlar uchun hisoblanadi: {n} ta baho yetishmaydi. Jarima boʻlmaydi: haftani baholash mumkin boʻlgan paytda oʻqituvchilarga dam olish haftasi deyilgan edi.',

  'No fine for {n} student who wasn’t rated.': 'Baholanmagan {n} ta oʻquvchi uchun jarima yoʻq.',

  // Missed ratings (RatingMissed.tsx).
  '{amount} soʻm': '{amount} soʻm',
  'To pay': 'Toʻlanishi kerak',
  Waived: 'Kechirilgan',
  'Ratings that were due and weren’t given by the time their lesson or week closed, and the fines for them.':
    'Dars yoki hafta yopilguncha qoʻyilishi kerak boʻlgan, lekin qoʻyilmagan baholar va ular uchun jarimalar.',
  Export: 'Eksport',
  Due: 'Kerak',
  Given: 'Qoʻyilgan',
  Missed: 'Qoʻyilmagan',
  'soʻm to pay': 'soʻm toʻlanishi kerak',
  'soʻm waived': 'soʻm kechirilgan',
  'A fine is {amount} now. Lessons are settled by themselves once they close, and weeks on Monday at 12:00.':
    'Hozir jarima {amount}. Yopilgan darslar oʻzi hisoblanadi, haftalar esa dushanba kuni soat 12:00 da.',
  'Settling…': 'Hisoblanmoqda…',
  'Settle now': 'Hozir hisoblash',
  'Nothing new to fine.': 'Yangi jarima yoʻq.',
  '{n} new fine.': '{n} ta yangi jarima.',
  'Couldn’t settle': 'Hisoblab boʻlmadi',
  'By teacher': 'Oʻqituvchilar boʻyicha',
  Fines: 'Jarimalar',
  'Not waived': 'Kechirilmagan',
  'No fines this month.': 'Bu oyda jarima yoʻq.',
  'A fine of a single lesson is split between its teachers.':
    'Bitta dars uchun jarima uning oʻqituvchilari orasida boʻlinadi.',
  'By day': 'Kunlar boʻyicha',
  'Lesson day': 'Dars kuni',
  'open|not settled': 'ochiq',
  'Nothing was due this month. Switch groups on under Lesson calendars.': 'Bu oyda baholash kerak boʻlmagan. Guruhlarni «Dars taqvimlari» boʻlimida yoqing.',
  '{name}’s fines': '{name}: jarimalar',
  'Which fines': 'Qaysi jarimalar',
  'Student not rated': 'Baholanmagan oʻquvchi',
  Fine: 'Jarima',
  'None here.': 'Bu yerda hech narsa yoʻq.',
  'Open again': 'Qayta ochish',
  'Why (optional)': 'Sababi (ixtiyoriy)',
  'Why it is waived': 'Nega kechirildi',
  Waive: 'Kechirish',
  'opened again by {name}': '{name} qayta ochgan',

  // The rating’s rules (RatingSettings.tsx).
  'Weight of the newest rating': 'Oxirgi bahoning vazni',
  'In a group’s month figure, the newest rating (of a lesson, or of a week) counts this much and everything before it the rest. 0.4 means 40 %.':
    'Guruhning oylik koʻrsatkichida oxirgi baho (dars yoki hafta uchun) shuncha, undan oldingilarning hammasi qolganini tashkil qiladi. 0,4 bu 40 % degani.',
  'Ratings for a group to count': 'Guruh hisobga olinishi uchun baholar',
  'A group counts in a student’s month once it has this many ratings in it.': 'Oʻquvchining guruhda shuncha bahosi boʻlganda, guruh uning oylik reytingida hisobga olinadi.',
  'Groups for a place on the board': 'Reyting jadvalida oʻrin uchun guruhlar',
  'A student has a place once this many of their groups count. With 2, a student in one group never has a place.':
    'Oʻquvchining shuncha guruhi hisobga olinganda u oʻrin oladi. 2 boʻlsa, bitta guruhdagi oʻquvchi hech qachon oʻrin olmaydi.',
  'Places the board shows': 'Reyting jadvalidagi oʻrinlar',
  'The board lists this many students, by a first name and an initial.': 'Jadvalda shuncha oʻquvchi koʻrsatiladi, ismi va familiyasining bosh harfi bilan.',
  'Extra days to rate':
    'Baholash uchun qoʻshimcha kunlar',
  '0: a lesson is rated on its own day and a week until its Sunday, until midnight. More: that many days longer. Fewer days count for weeks from the next one on: a week begun keeps the days it was given.':
    '0: dars oʻsha kuni, hafta esa yakshanbagacha, yarim tungacha baholanadi. Koʻproq: shuncha kun uzoqroq. Kunlar kamaytirilsa, haftalar uchun bu keyingisidan amal qiladi: boshlangan hafta oʻz kunlarini saqlaydi.',
  days: 'kun',
  'Lessons a week that must be rated': 'Haftada baholanishi shart darslar',
  'For a group that is switched on: its first lessons of each Monday-to-Sunday week.':
    'Yoqilgan guruh uchun: dushanbadan yakshanbagacha boʻlgan har haftaning birinchi darslari.',
  lessons: 'dars',
  'Fine for a missed rating': 'Qoʻyilmagan baho uchun jarima',
  'For each student who had to be rated, for a lesson or for a week, and wasn’t. A fine keeps the amount it was made with.':
    'Dars yoki hafta uchun baholanishi kerak boʻlgan, lekin baholanmagan har bir oʻquvchi uchun. Jarima yozilgan paytdagi miqdorida qoladi.',
  'soʻm': 'soʻm',
  'Hour of the evening reminder': 'Kechki eslatma soati',
  'Teachers with ratings still missing are told once that evening, at this hour, Tashkent time.':
    'Hali hammasini baholamagan oʻqituvchilarga kechqurun shu soatda, Toshkent vaqti bilan bir marta xabar beriladi.',
  'o’clock': ':00',
  'Rating rules': 'Reyting qoidalari',
  'How a month’s rating is worked out, and what teachers must do. A change applies from the moment it is saved.':
    'Oylik reyting qanday hisoblanadi va oʻqituvchilar nima qilishi kerak. Oʻzgarish saqlangan paytdan kuchga kiradi.',
  'Couldn’t load the rules': 'Qoidalarni yuklab boʻlmadi',
  'Only a manager, the CEO or the IT moderator changes the rules.': 'Qoidalarni faqat menejer, CEO yoki IT moderator oʻzgartiradi.',
  'The month and the board': 'Oy va reyting jadvali',
  'What teachers must do': 'Oʻqituvchilar nima qilishi kerak',
  'Last changed by {name}, {when}': 'Oxirgi oʻzgartirgan: {name}, {when}',
  'These are the rules the platform started with.': 'Bular platforma ishga tushgandagi qoidalar.',
  'Kept off the board': 'Reyting jadvalidan yashirilganlar',
  'Find a student by name': 'Oʻquvchini ism boʻyicha topish',
  'A student kept off the board still sees their own figure, and that they aren’t shown. The others move up.':
    'Yashirilgan oʻquvchi oʻz koʻrsatkichini va koʻrsatilmayotganini koʻraveradi. Qolganlar yuqoriga koʻtariladi.',
  'No student with that name in your branches.': 'Filiallaringizda bunday ismli oʻquvchi yoʻq.',
  'Nobody is kept off the board.': 'Jadvaldan hech kim yashirilmagan.',
  'Kept off by {name}, {when}': '{name} yashirgan, {when}',
  'Kept off by {name}': '{name} yashirgan',
  'Off the board': 'Jadvalda yoʻq',
  'On the board': 'Jadvalda',
  'Let back': 'Qaytarish',
  'Keep off': 'Yashirish',

  // Issue reports (Reports.tsx).
  'Answer key looks wrong': 'Javob kaliti notoʻgʻriga oʻxshaydi',
  'Typo or wording': 'Imlo xatosi yoki ifoda',
  'Unclear or ambiguous': 'Tushunarsiz yoki ikki maʼnoli',
  'Image or graph broken': 'Rasm yoki grafik buzilgan',
  'Math or formatting': 'Formulalar yoki formatlash',
  'A practice set': 'Mashq toʻplami',
  Homework: 'Uy vazifasi',
  'A level check': 'Daraja tekshiruvi',
  'A competition': 'Musobaqa',
  'What students flagged on questions, in a test or in the question bank. Fix the question, then resolve the report.':
    'Oʻquvchilar testda yoki savollar bankida savollarga qoldirgan belgilar. Savolni tuzating, keyin xabarni hal qilingan deb belgilang.',
  'Which reports': 'Qaysi xabarlar',
  'Open|state': 'Ochiq',
  Resolved: 'Hal qilingan',
  'Couldn’t change the report': 'Xabarni oʻzgartirib boʻlmadi',
  'Nothing open. Reports students send from a test or a set of questions show up here.':
    'Ochiqlari yoʻq. Oʻquvchilarning testdan yoki savollar toʻplamidan yuborgan xabarlari shu yerda chiqadi.',
  'Nothing resolved yet.': 'Hozircha hal qilinganlar yoʻq.',
  'The newest {n} are shown.': 'Eng yangi {n} tasi koʻrsatilgan.',
  'Question bank, {subject}': 'Savollar banki, {subject}',
  '{title}, version {version}': '{title}, {version}-versiya',
  'Test removed': 'Test oʻchirilgan',
  'A set of questions': 'Savollar toʻplami',
  Technical: 'Texnik',
  Resolve: 'Hal qilish',
  Reopen: 'Qayta ochish',

  // Mako’s reported answers (MakoReports.tsx).
  'Answers of Mako that students reported in the app. Look at each one, then resolve the report.':
    'Oʻquvchilar ilovada xabar bergan Mako javoblari. Har birini koʻrib chiqing, keyin xabarni hal qilingan deb belgilang.',
  'Wrong answer': 'Notoʻgʻri javob',
  'Hard to understand': 'Tushunish qiyin',
  Offensive: 'Haqoratli',
  'An answer in a conversation': 'Suhbatdagi javob',
  'An explanation of a homework mistake': 'Uy vazifasidagi xatoning tushuntirishi',
  'A hint': 'Maslahat',
  'A new question Mako made': 'Mako tuzgan yangi savol',
  'Nothing open. Answers students report in the app show up here.': 'Ochiqlari yoʻq. Oʻquvchilar ilovada xabar bergan javoblar shu yerda chiqadi.',
  'Open the question': 'Savolni ochish',
  'The student asked': 'Oʻquvchi soʻradi',
  'Mako answered': 'Mako javob berdi',
  'Show older ones': 'Eskiroqlarini koʻrsatish',

  // Term grades entered by hand (TermGrades.tsx).
  'Mid-term and final results of exams sat outside the platform. An exam set here gives its own results. Both count in the grades; students see them on their Rating page, parents in the app.':
    'Platformadan tashqarida topshirilgan imtihonlarning oraliq va yakuniy natijalari. Bu yerda belgilangan imtihon oʻz natijalarini beradi. Ikkalasi ham baholarda hisobga olinadi; oʻquvchilar ularni «Reyting» sahifasida, ota-onalar ilovada koʻradi.',
  Term: 'Davr',
  'Choose a group to enter its grades.': 'Baholarni kiritish uchun guruhni tanlang.',
  'Nobody is in this group now.': 'Hozir bu guruhda hech kim yoʻq.',
  'Out of': 'Maksimum',
  'Awarded on': 'Baho sanasi',
  '{n} of {total} entered': '{total} tadan {n} tasi kiritilgan',
  Percent: 'Foiz',
  Entered: 'Kiritilgan',
  'Score of {name}': '{name} bali',
  'awarded {date}': '{date} dagi baho',
  'Not yet': 'Hali yoʻq',
  '{n} score isn’t a number from 0 to {max}.': '{n} ta qatorda ball 0 dan {max} gacha son boʻlishi kerak.',
  'An empty score takes a grade away.': 'Ball oʻchirilsa, baho ham oʻchadi.',
  'Save {n} grade': '{n} ta bahoni saqlash',

  // HolliHop writes (Writes.tsx).
  'HolliHop writes': 'HolliHopga yuborilganlar',
  'Attendance the app sends to HolliHop after each lesson.': 'Ilova har bir darsdan keyin HolliHopga yuboradigan davomat.',
  'Couldn’t load the writes': 'Yuborilganlarni yuklab boʻlmadi',
  'Dry run: nothing is sent to HolliHop yet': 'Sinov rejimi: HolliHopga hozircha hech narsa yuborilmaydi',
  'Writing switches on after the supervised test lesson. Until then, mark attendance in HolliHop as usual.':
    'HolliHopga yuborish nazorat ostidagi sinov darsidan keyin yoqiladi. Ungacha davomatni HolliHopda odatdagidek belgilang.',
  'Show writes': 'Yuborilganlarni koʻrsatish',
  'Needs a person': 'Eʼtibor kerak',
  'Couldn’t retry': 'Qayta urinib boʻlmadi',
  Sends: 'Nima yuboriladi',
  'Attended|mark': 'Kelgan',
  'queued {when}': '{when} dan beri navbatda',
  '{n} attempt': '{n} ta urinish',
  'Nothing needs a person. 🎉': 'Hech narsa eʼtibor talab qilmaydi. 🎉',

  // Students without a parent's number (Issues, spec 12.5).
  'No parent’s number': 'Ota-ona raqami yoʻq',
  'Parents’ numbers to fix': 'Tuzatish kerak boʻlgan ota-ona raqamlari',
  'HolliHop’s “the system may use this mobile”: yes for {yes} parents’ numbers, no for {no}, not said for {unsaid}. For now messages go to all of them.': 'HolliHopdagi “tizim shu raqamga yozishi mumkin” belgisi: {yes} ta ota-ona raqamida ha, {no} tasida yoʻq, {unsaid} tasida koʻrsatilmagan. Hozircha xabarlar hammasiga yuboriladi.',
  'Parents without a number get no SMS or Telegram message when the support teacher marks homework not done, and neither does a number on more than 5 students. Put each parent’s own mobile number in the student’s contact persons in HolliHop.': 'Qoʻshimcha yordam oʻqituvchisi uy vazifasini bajarilmagan deb belgilaganda, raqami yoʻq ota-onalarga SMS ham, Telegram xabari ham bormaydi; 5 tadan ortiq oʻquvchida turgan raqamga ham bormaydi. HolliHopʼda oʻquvchining kontakt shaxslariga har bir ota-onaning oʻz mobil raqamini yozing.',
  'One parent’s number on many students': 'Koʻp oʻquvchida bitta ota-ona raqami',
  'Every student has a parent’s number.': 'Barcha oʻquvchilarning ota-ona raqami bor.',

  // The parents' part of the app: the school's phone, teachers without a number (spec 12.7).
  'Couldn’t load the phone': 'Telefonni yuklab boʻlmadi',
  'The school’s phone': 'Maktab telefoni',
  'Parents can call it from the app, on the page with the teachers. Empty: the app shows none.':
    'Ota-onalar unga ilovadan, oʻqituvchilar sahifasidan qoʻngʻiroq qila oladi. Boʻsh boʻlsa, ilova koʻrsatmaydi.',
  'Save phone': 'Telefonni saqlash',
  'Teachers parents can’t call':
    'Ota-onalar qoʻngʻiroq qila olmaydigan oʻqituvchilar',
  'Parents see each teacher’s phone number in the app. A number that somebody else at the school has too isn’t shown. If it is the teacher’s all the same, say so here. If not, correct it in HolliHop, or put their own number on the Employees page.':
    'Ota-onalar ilovada har bir oʻqituvchining telefon raqamini koʻradi. Maktabda boshqa odamda ham bor raqam koʻrsatilmaydi. Agar u baribir oʻqituvchiniki boʻlsa, shu yerda tasdiqlang. Boʻlmasa, HolliHopda toʻgʻrilang yoki «Xodimlar» sahifasida oʻz raqamini kiriting.',
  'Parents can call every teacher.':
    'Ota-onalar har bir oʻqituvchiga qoʻngʻiroq qila oladi.',

  'Only phones and networks used before':
    'Faqat avval ishlatilgan telefon va tarmoqlar',
  'On until {when}':
    '{when} gacha yoqilgan',
  'Switch it on when Telegram says that somebody may be guessing parent codes. Parents who are signed in don’t notice. A new phone can sign in only from a network where parents used the app before, such as the school’s Wi-Fi. It goes off by itself.':
    'Telegramda kimdir ota-ona kodlarini topishga urinayotgani haqida xabar kelganda yoqing. Ilovaga kirib boʻlgan ota-onalar hech narsani sezmaydi. Yangi telefondan faqat ota-onalar ilovani avval ishlatgan tarmoqda, masalan maktab Wi-Fi tarmogʻida kirish mumkin. Oʻzi oʻchadi.',
  'For how long':
    'Qancha vaqtga',
  'Switched on by {name}':
    '{name} yoqgan',
  'the teacher {name}':
    'oʻqituvchi {name}',
  'another teacher':
    'boshqa oʻqituvchi',
  'the employee {name}':
    'xodim {name}',
  'another employee':
    'boshqa xodim',
  'the student {name}':
    'oʻquvchi {name}',
  'a student':
    'oʻquvchi',
  'a parent of {name}':
    '{name}ning ota-onasi',
  'a parent':
    'ota-ona',
  'the web account of {name}':
    '{name}ning veb-akkaunti',
  'a web account':
    'veb-akkaunt',
  'Somebody else has it too':
    'Bu raqam boshqa odamda ham bor',
  'for {n} hour': '{n} soatga',

  'Is {phone} really {name}’s own number? All parents of their students will see it.':
    '{phone} haqiqatan ham {name}ning oʻz raqamimi? Uni oʻquvchilarining barcha ota-onalari koʻradi.',
  'It is the teacher’s': 'Oʻzining raqami',
  'What the office said of numbers:': 'Maʼmuriyat raqamlar haqida aytgani:',
  'Take back':
    'Bekor qilish',
  'Groups without attendance in the app':
    'Ilovada davomati olinmaydigan guruhlar',
  'They had lessons in the last {days} days, and nobody took the attendance in the app. Their parents see only the absences set in HolliHop, never that the child came.':
    'Oxirgi {days} kunda ularda darslar boʻlgan, lekin ilovada hech kim davomat olmagan. Ota-onalar faqat HolliHopda belgilangan qoldirilgan darslarni koʻradi, bola kelganini hech qachon koʻrmaydi.',
  '{n} of {all} groups with lessons.':
    'Bu darslari boʻlgan {all} guruhdan {n} tasi.',
  'Absences in HolliHop':
    'HolliHopda qoldirilgan darslar',
  'Every group with lessons has attendance in the app.':
    'Darslari bor barcha guruhlarning ilovada davomati bor.',

  'Not the teacher’s':
    'Oʻqituvchiniki emas',
  'The teacher’s':
    'Oʻqituvchiniki',
  'It isn’t the teacher’s':
    'Oʻzining raqami emas',
  'The office said it isn’t theirs':
    'Maʼmuriyat bu uning raqami emas degan',
  'Parents see these, though a student with the teacher’s surname, or that student’s parent, has the number too. Look whether one is really somebody else’s, such as the other parent’s:':
    'Ota-onalar bu raqamlarni koʻradi, lekin oʻqituvchi familiyasidagi oʻquvchida yoki uning ota-onasida ham shu raqam bor. Boshqa odamniki, masalan ikkinchi ota-onaniki emasligini tekshiring:',
};
