# MakonBook Platform — Spec v1

Status: **agreed plan, not yet implemented.** Covers the Go API (this repo), the
React admin web app, and the next phases of the Expo app (`makonbook-mobile`).
The existing placement-test spec lives in `makonbook-mobile/sat-makon-placement-test-spec.md`
and stays valid except where section 10 below changes it.

---

## 1. What we are building

A platform for current MakonBook students only, with three products on top of one
backend:

| Product | Users | Phase |
|---|---|---|
| **Attendance by QR** — teacher shows a rotating QR, students scan it, result is written to HolliHop | students, teachers, admins | 2 |
| **SAT practice tests** — Bluebook-style adaptive tests written by MakonBook's main teachers, usable offline | students, teachers, content authors | 3 |
| **Vocabulary bank** — Anki-style spaced repetition (FSRS) | students | 4 |
| Parent access (see child's attendance, report problems to admins) | parents | 5 |
| Placement (Level Check) test — public, no login, unchanged in spirit | prospective students + staff | exists |

Access (except placement) is limited to people who are active in HolliHop, and to students who signed up
themselves on the web (section 21: they see some practice tests and the vocabulary, no classes, until they
enrol).

## 2. Decisions log

| # | Decision | Notes |
|---|---|---|
| D1 | Placement test stays **public**: offered on first launch, no login, nothing stored. | Taken under staff supervision. Since 2026-12-06 the phone app offers it in its first run: the level it gives stays on the phone and is sent as `placement` with the onboarding answers (22.3); the answers themselves are never sent. |
| D2 | **Login = mobile number** from HolliHop. Initial password = last 4 digits. Forced password change on first login; user may also set a username. Problems are fixed by admins in HolliHop. | |
| D3 | Attendance is a **student–teacher** flow in the app and is **written directly to HolliHop** (`SetStudentPasses`). | Admins stop marking presence by hand. Billing stays with admins (see 8.6). |
| D4 | Online and one-to-one lessons are **excluded** from app attendance. | |
| D5 | Admin panel is a **small React web app**. | |
| D6 | Parents: later phase. Telegram (bot login/reset): later. Vocabulary: later, Anki-style (FSRS). | |
| D7 | Hosting: **Hetzner VPS, Germany**. | Chosen knowingly; see 16. |
| D8 | Mobile: **development builds** (not Expo Go), Android + **iOS**. | |
| D9 | Placement JSON keeps integer IDs; gains explicit `type` and multi-answer grid-ins. | |
| D10 | Practice content: questions stored in Postgres, tests **published as immutable JSON packages** for offline download. | |
| D11 | Students/teachers who leave are **deactivated, not hard-deleted**. | Changed from the original sync note: attendance, attempts and vocab progress exist only in our DB, and a bad sync must not be able to wipe them. A returning student keeps the same HolliHop `ClientId` and is simply reactivated (password reset to default + forced change). |
| D12 | A substitute teacher who isn't on the HolliHop schedule item **cannot open attendance**; an admin updates the schedule in HolliHop first. | For now; revisit if it becomes a burden. |
| D13 | **Late** = scanned after lesson start + 10 min. Teachers may correct marks for **24 h** after the lesson. | |
| D14 | One account may be logged in on **several devices** at once; device binding applies only within an attendance session. | A stricter device policy may come later. |
| D15 | **Force update**: the API exposes a minimum supported app version; older apps are blocked with an "update the app" screen. | Phase 1. |
| D16 | Students see their own **attendance table** in the app. Marks come from **HolliHop** (synced read-only, so history before the app and admins' corrections are included), with **late** added from the app's scans. | Phase 2; see 8.7. |
| D17 | **Billing**: teachers only decide present/absent. An absence is **billed by default**; only admins make it unbilled (when a student informs them), in HolliHop. The app never sends "not billed". | See 8.6. |
| D18 | **Admin sign-in uses HolliHop credentials.** HolliHop checks the login and password (`GetMemberAuthKey`); MakonBook stores neither, nor the key HolliHop returns. HolliHop has no roles, so an **access list** in our DB says who may use the panel: **super admins** (every branch, manage the list) or **branch admins** limited to any set of offices — enforced in every admin query, not only in the page. Fired staff are refused at sign-in; removing someone from the list ends their sessions at once. Since 2026-12-10 the list gives each person a **role** instead (D57, 13.1). | First grant is a server command (`makonbook admin grant`). |
| D19 | **Practice content = SAT MAKON's own bank**, cleaned by an AI review before loading. | The bank is the teachers' own material. See 9.1. |
| D20 | **Every active student sees every practice test**; a test stays **locked until all its questions are approved**. Scores are an **estimated 200–800**. | Tests open one by one as review finishes. |
| D21 | **Every question that isn't green gets an AI fix** (even made up, labelled so). It is approved one of two ways: by an **editor** in the panel (a list of trusted teachers granted by super admins), or by a **vote of the teachers' Telegram group** on the original next to the fixed version. No blind solving. | Changed 2026-10-20 (was: reviewers solve blind first). See 9.4. |
| D22 | **Sign-up is open to everyone, for student accounts only**; teachers and support teachers come only from HolliHop. A new account proves a phone number by **SMS code** (Eskiz.uz); **Google sign-in** exists too. Phone + password login is unchanged. | 2026-11. See 21. |
| D23 | Self-registered students are **students like the others**, in `students` (`source = 'self'`, ids −1000001 and down). When the same verified phone shows up in HolliHop as a **new** student, the sync **re-keys their row to the HolliHop ClientId**: one account, keeping everything they did. A person **already stored** from HolliHop who gets that phone is **not merged**: admins see a data-quality issue. | Merging two histories is left to people (an open item). |
| D24 | A **sign-up whose verified phone already signs in an enrolled person** (a HolliHop student or teacher) makes no account: the client shows whose it is ("Diyora A. — is this you?") and, on yes, sign-up signs into that account, sets the password chosen and links Google. A number a **registered** student already has refuses sign-up ("This phone number already exists": sign in or reset the password). | Proving the phone is proving the account (as a reset). Changed 2026-11-05 (was: any existing account was signed into without asking). |
| D25 | People may **set their own name**; the sync never overwrites it. They see it; teachers, admins and parents keep seeing HolliHop's. Groups, classes and attendance stay HolliHop-only. | |
| D26 | **Registered** (not yet enrolled) students see the mock tests **DAY1–DAY10** only; the rest of practice (statistics, Ask later, reports, goals) and the vocabulary are open to them. Enrolled students see everything, as before. | `practice_tests.open_to_all`. |
| D27 | Registered students **may sign in to the phone app** (no classes; DAY1–DAY10 open). | For now; **revisit** (the app was built for SAT MAKON's students). |
| D28 | **Sign-up starts with an identity**: an **email** proved by a 6-digit code sent to it, or **Google**. The **phone** (SMS code) comes second, verified *with* that identity, and only then is the account made or linked. Each identity can show the owner of **one phone at most** (`identity_spent` after). People can sign in with their email too. Phone-first sign-up is gone. | 2026-11-06. Stops a phone number from being looked up without an email or Google account behind it; only the web used phone-first sign-up. |
| D29 | **Telegram** is a third identity (the Login Widget) and a **free way to prove the phone** next to SMS: the sign-in bot (its own bot) asks for the person's **own contact**; only +998 numbers. | 2026-11-06. Saves SMS costs; Telegram is widespread in Uzbekistan. |
| D30 | **A phone shared through the bot links that Telegram account** to whoever signs up or resets with it (never taken from someone else active, never replacing another link). A sign-up whose Telegram identity is the **same Telegram account that shared the phone** signs straight into the phone's owner, registered or enrolled. | 2026-11-07, after a free account owner coming back with Telegram was told "already exists". |
| D31 | **Accounts reworked** (supersedes D24, D28–D30): sign in or sign up with an **email code**, **Google** or **Telegram** (its OpenID Connect flow, which can share a **verified phone**) — no phone step at sign-up. An account without a phone is **locked** from the content until it adds one (SMS code or Telegram). **Proving a number someone else has merges the phoneless account into theirs** (no "Is this you?", no "already exists"). Photos are copied, never hotlinked. Telegram's old hash widget and the "share my number" bot are gone. | 2026-11-08, decided by the product owner: proving the number is proof enough. |
| D32 | People **set or remove their own photo**; once they have, the Google/Telegram picture is **never copied over their choice**. | 2026-11-09. |
| D33 | **Roadmaps** (section 22): SAT MAKON's curriculum is **imported from files, never committed**, one version per change, progress **kept by lesson id**. Enrolled students get the courses their **groups' disciplines** teach; registered students choose through **onboarding** and get the **first country free**. | 2026-11-10, for the web. |
| D34 | A roadmap lesson is **done** when its **level check is passed (≥ 70 %)** and **every homework set is finished at any score**; lessons open **one after another in course order**. Level checks and homework are **drawn from the approved bank and graded on the server**, preferring questions the student hasn't had. | 2026-11-10. |
| D35 | Onboarding levels: the phone app's **Level Check level comes first** for a subject it placed; otherwise a section score **below 500 → Foundation, 500–690 → Pre-SAT, 700+ → Advanced**; a total counts half for each section; no score → Foundation. | 2026-11-10; bars raised from 450 / 600, and the Level Check put ahead of the score, 2026-12-06. |
| D36 | **University logos** on the roadmap stops are used **with the universities' permission** (confirmed by SAT MAKON) and, as trademarks in a public repo, **never committed**: they are loaded from the server's curriculum folder into the database and served by the API. | 2026-11-10. |
| D37 | **Assignments** (section 23): teachers give their groups **homework, level checks and exams with deadlines**. Every student of the group gets the **same questions**; work after the deadline is taken and **marked late**; an exam is a mock test whose **first finished attempt** counts (retakes allowed); an assigned curriculum level check or homework **counts for the roadmap**. **Every current teacher of a group** may assign to it; content creation stays with the editors (9.4). | 2026-11-08, the product owner. |
| D38 | A group whose discipline names the subject but **no level** takes the level from **HolliHop's group level**; without a subject, no roadmap. | 2026-11-08. |
| D39 | **In-app notifications** (a table, the web's drawer): a new assignment notifies the group's students. Nothing outside the app yet; Telegram later. | 2026-11-08. |
| D45 | **Gamification** (section 27): XP is awarded by the server, once per thing done, for everything it already records (answers, tests, assessments, reviews, games, reading, competitions, attendance); levels with titles, a streak of active days, three daily and three weekly quests, thirteen achievements; for every student with a phone, free accounts included; **no XP leaderboard** (ranking stays the teachers' rating, 11.5's board and competitions'). | 2026-11-20. |
| D46 | **Mako's room** (section 28): the old MakonRoom comes over as the mascot's room. Six slots, one item each, twenty items; a default per slot and the rest unlocked by the figures gamification already has (level, XP, best streak, word reviews, quests done). **Cosmetic only, and nothing is bought**: XP is never spent. The server keeps the layout and accepts only unlocked items; the web draws the room. Earned achievements stand on the room's shelves. No visiting each other's rooms yet (the old friends feature didn't come over). | 2026-11-25. |
| D47 | **The teachers' rating** (section 29): the old MakonBook's ranking comes over in two parts, and this is the first: teachers rate each lesson on five things, and students get a month's figure and a board. The rules are the old defaults (newest rating weighs 0.4, two ratings for a group to count, two such groups for a place, the top thirty, a week to change a lesson). The board is for enrolled students and teachers, never public, by a first name and an initial. **Operations stay out for now**: confirmed lesson calendars, the nightly deadline, reminders, missed-rating reports and penalties, and the managers' settings. | 2026-12-01. |
| D48 | **The rating's operations** (29.6 to 29.11), **term grades** (30) and **who uses the platform** (31). The old MakonBook made sure ratings were given: lessons rated on their own day, the week's first three mandatory, an evening reminder, a fine for each one missed, a daily summary and a month's report with an export, and the rules as settings. All of it comes over, with two changes for this platform. **Lesson days are HolliHop's schedule** (which attendance already runs on), not a second calendar entered by hand: admins only cancel a day or add one. **Nothing is due until an admin switches a group on**, so no teacher is fined for a group nobody meant. The fine stays at 5,000 UZS (the owner's decision, 2026-12-02); a fine of a lesson with several teachers is split between them. Admins work in the admin panel. The summary goes to the admins' Telegram chat (the panel has no notifications). The export is CSV, which spreadsheets open. | 2026-12-02. |
| D49 | **The Arena** (section 32): SatTashkent's Duels, built into the web app (no separate site, no single sign-on) and named Arena. Live **1-on-1 duels** on approved multiple-choice bank questions, the same questions for both at the same time; **students, free accounts included, and teachers** play, teachers marked as such everywhere; a player shows as their **username, else first name and initial**. Ranked matches move an **Elo rating per subject**; bots, rooms, friends, Live spectating (**no camera**), chat and student-made cups are part of it; cups unmoderated at first. Duels earn **XP** (daily cap) and their own achievements. Web first; the phone later. | 2026-12-04. |
| D50 | **Automatic moderation with Claude** (section 33): what students write for others to read is checked by a Claude model before others see it, in place of D49's "unmoderated at first": Arena chat messages (held until they pass), cup names, usernames and the names people type, shared decks, and every Arena report (clear cases taken down at once). It **never stands in the way**: when the check is off or can't answer, the text goes through unchecked. Anything about **self-harm** alerts the admins. The office sees and **undoes** every action in the admin panel. The key lives only on the server; the model is a setting, **Claude Haiku 5.5 by default** (the owner's choice). | 2026-12-05. |
| D51 | **Mako the tutor** (section 34): the mascot becomes an AI tutor for **enrolled students** only, on bank questions in sets and every review: hints (also **allowed in open homework and level checks**, counted for the teacher), Ask, **Solve together** (step by step, the student doing each step) and **Remix** (a new question on the same skill, before or after the original is answered). **Haiku for easy and medium questions, Sonnet for hard ones**; 50 typed messages a student a day and one new remix in any 15 days (the owner's choices, 2026-12-06). Teachers see **counts only**, never the words. Cost kept low by making what can be shared once per question (guides, remixes) and answering the buttons from it; only typed messages reach a model, within a daily allowance. | 2026-12-06. |
| D52 | **Mid-term and final exams** (section 35), from the old MakonBook's term exams: the office sets an exam for groups (each in its subject), sittings on paper on **test variants kept for exams** (never published, their questions out of the bank for good), a main sitting per subject and retakes on new variants. The groups' teachers (and the room's teacher) **type each paper's answers** into a sheet that checks them against the key, mark papers checked, absent, late or annulled, every change journalled (since D59 the examiners do this in the admin panel). **Publishing writes the term grades** (section 30: right answers out of the questions) and tells the students, now or at a set time once every paper is done; a student sees right, wrong and skipped by number, never the questions, and may **ask once for a re-check within three days**, which a teacher answers by keeping or correcting the result. Taking the exam in the browser comes later; the old locked Windows app only if asked. | 2026-12-06. |
| D53 | **Support lessons** (section 36), from the old MakonBook's support booking: extra lessons in small groups with **support teachers**. HolliHop has **no mark** for a support teacher (GetTeachers gives a name, phone, a free-text status and Fired), so **admins choose them** among the synced HolliHop teachers in the panel, **each for one branch**: a branch admin only for their own branches, and only a teacher of their branches' groups or one teaching no group. Students of the branch (enrolled only) **ask for a topic**; the support teacher **plans a session** for it inside their weekly hours and the waiting requests join it, oldest first; later requests join a planned session that is still open. Students cancel online until a few hours before (the teacher's notice, 2 by default) and **rate a lesson privately** (the office reads names, the teacher doesn't). Topics are one list for every branch, set by super admins. | 2026-12-06. |
| D54 | **Students' reports are voted on by the teachers and fixed by the AI** (9.6): a question report goes to the teachers' Telegram group; three teachers calling it genuine send the question to Claude Opus, whose fix is applied at once with no approval (the owner's decision); three saying it isn't close the reports. What the AI can't fix goes to the editors. | 2026-12-08. |
| D55 | **Teachers' SAT results** (section 37): the statistics the CEO reads of each teacher's students' SAT scores, from the score reports teachers post in the results group. **Every result is kept, one teacher is credited per subject** (the main teacher of the student's group of that subject in its last two months before the test, so covers never win; however long ago the student left), and a subject **counts** at Math 770 and Reading and Writing 700, thresholds a super admin sets. Each student's **best** score per subject counts, once. Students who joined after the test, or aren't in HolliHop, never count. From now on only **College Board's own PDF** counts (the bot takes it from anyone; the teacher always comes from HolliHop); the group's history (PDFs and pictures) is imported once, a nameless picture credited to the sender's teacher. A statistics section in the admin panel for now; the CEO's own role later. | 2026-12-09. |
| D56 | **The school's statistics** (section 38): a page for the CEO, super admins only, of the school as HolliHop keeps it: who studies now, who came, stayed and left, the trial lessons, the teachers with their students and **academic hours** (90 minutes, one lesson), branch by branch, the year so far against the **same days of the year before**. **Read from HolliHop, nothing stored**; HolliHop keeps no history of statuses, so students who came are counted by what they are now, and the day someone stopped is estimated from their groups and their card. **Trial lessons are counted from the CRM's leads**, whose status says whether the lead came: attendance can't, since a student's first day is marked absent ("demo") either way. No money. | 2026-12-10. |
| D57 | **Roles in the admin panel** (13.1): each person on the access list has **one role**: **CEO**, **IT moderator**, **manager**, **admin**, **methodist** or **examiner**. A role is a set of **rights** the server checks on every route (the panel only lays itself out by them). Only an admin is limited to branches; every other role sees all of them. The CEO and the IT moderator have every right and are made **only on the server** (`makonbook admin grant … --role ceo|it`); the CEO's panel opens on the school's figures with the rest folded under More, the IT moderator's shows everything and alone moderates the Arena day to day. A manager runs the school (figures, attendance, HolliHop, the rating, support, practice, parents, the access list) with **no exams and no Arena**. The CEO and the IT moderator give and change managers, admins, methodists and examiners; a manager gives admins, methodists and examiners. Nobody changes their own access; the last CEO or IT moderator can't be removed. Every change is kept (who, what, by whom). **Only examiners type the exams' papers** (35); nobody else sees exams but the CEO and the IT moderator. The old super admins became IT moderators; branch admins stayed admins; editors became methodists. | 2026-12-10, the product owner. |
| D58 | **SATMAKON accounts in the admin panel** (13.2): someone HolliHop doesn't list gets an account of ours, a **username and a password**, with one role like anyone on the access list. Whoever may give that role makes the account and gets a **one-time setup link** (48 hours) to send on; the person **chooses their own password** there (10 to 128 characters, without the username), and a new link replaces a forgotten one. The sign-in page asks which: a HolliHop login or a SATMAKON account. Taking the access away deletes the account. The CEO and the IT moderator can be SATMAKON accounts too, made only on the server. | 2026-12-10, the product owner. |
| D59 | **The examiners' workspace** (35): the exams' papers are typed, checked, published and re-checked **in the admin panel by the examiners** (whoever has the `exams` right: examiners, the CEO, the IT moderator), every paper of every sitting. Teachers no longer see sittings, papers or re-checks in the web app, and aren't told about re-checks; the teacher in the room is a name on the sitting only. The examiner's panel opens on **To do**: papers to type, re-checks to answer, sittings ready to publish, retakes to arrange, then the sittings coming up by day. A sitting's page is its **answer sheet**: the papers in a list, one typed at a time on a drawing of the printed answer sheet (bubbles, and math boxes for grid-ins), right and wrong previewed from the key, saved together; after publication a paper is corrected with a reason, and its re-check is answered on the same page. | 2026-12-10, the product owner. |
| D60 | **Push notifications** (section 39): what the notifications table holds also goes to people's phones, through **Expo's push service**. A phone belongs to a session; a notification row is the outbox the worker sends from. Each person switches categories off one by one; the night is quiet. **Parents get a list and pushes too** (the child absent or late, a rating, a term exam's results, the office's answer). | 2026-12-07. Replaces D39's "nothing outside the app yet". |
| D61 | **Courses and the course grade** (section 40): a group's course runs to its next final (the same group goes on from level to level, so finals end courses, never the name); each student gets a grade a course from four parts, **teacher assessment 10, monthly exams 20, mid-term 30, final 40**, which the examiners can change; a part not there yet is left out and the others scaled up; absent, late or annulled counts 0 until a retake; a percent and a letter on a scale the office sets. **Monthly exams** join the mid-term and the final, and a group sits as many exams as the examiners set, whenever they set them: the exam plan per level only reminds. Mid-terms and finals show the result only, monthly exams the test too (planned); the watermark is "SAT MAKON". | 2026-12-12, the product owner. |
| D62 | **The new Foundation course** (section 41): SAT MAKON's Foundation Math course, built from the three Foundation workbooks in the private repository `nazacd/satmakon-curriculum`, replaces the roadmaps' old `math-foundation` for everyone from one date; old progress is kept, not shown. 36 lessons in 12 units (3 months), each written as steps with worked examples and "your turn" exercises, then class work, a level check (80 %), core and extra homework; a checkpoint per unit and a month test per month (practice only: the paper monthly exams stay). A lesson is **done** when its level check is passed and its core homework finished. Group students follow their class (a lesson opens when they finished the one before **or** their group reached it; the group's lesson is counted from its lesson days and the teacher can correct it); free accounts see the whole map and open the first **3 lessons**. Class work belongs to the student alone. The teacher's view is on the web first. 2026-12-17: while the course is served, the old `math-foundation` disappears from every app, the phone's too, through the API (41.5); its progress stays stored. | 2026-12-16, the product owner; the hiding 2026-12-17, the product owner. |
| D63 | **Foundation practice, marking and progress** (sections 41.6–41.12): students type maths answers; the server marks them, in Go for plain numbers and otherwise with the **marker**, a SymPy service built on the server from the private curriculum repository (internal network, no internet; down: `503`, nothing lost; 60 marker calls a minute per person). Own-pace sets (warm-up, class work, core and extra homework, extra practice) give **two tries** an exercise (a wrong form or an unreadable answer uses none); the level check, the unit checkpoints and the month tests are **tests** marked on submit (checkpoints and month tests timed, 3 minutes an exercise rounded up to 5, late submits marked and flagged); pass marks come from the package. A level check's **retake swaps** each exercise for an unseen one of the same set and difficulty, drawn (like extra practice) only from exercises the course names nowhere else, so no answer shown in practice is ever asked in a test. Exercises a person marks are **self-checked** and never scored. **A group's lesson** is counted from an anchor (lesson 1 on the later of the group's start and the course's first import) by its **held lessons** (attendance taken; the schedule for a group that takes none), and a teacher's **"Today: lesson N"** sets a new anchor. Teachers see their groups' progress and each student's work **read only**, and may set **due dates** (core homework, a checkpoint, a month test) that notify the group. XP: an own-pace set or a level check the first time 15 + right answers, a level check passed 20, a checkpoint 15 + right, a month test 30 + right, on time 10, the whole course 200. | 2026-12-16, the product owner's answers 2–6 (curriculum integration plan). |
| D64 | **Departments, regions and points** (37 and 38.5): every office is placed in the **Online department**, an **offline branch** of a region (Tashkent, Bukhara, Gulistan…) or **left out** (Drujba, AP, Texnopark, Yoshlar Markazi), on School → Branches; both statistics pages filter by department, then region, then branch, and offices left out count nowhere. A student HolliHop doesn't have in a group before the test always counts for **Online**: their teacher's subject for the first account that sent the report with a teacher, the rest **with no teacher**; so SATMakon Support's reports count for Online and move to a teacher who sends them again. **Not ours** is only ever a person's choice. Teachers are ranked by **points**, each top score earning a fixed number from a table set in Results settings (Reading and Writing 700 = 1, half a point more each 10, 800 = 6; Math 770 = 1, 780 = 1.5, 790 = 2, 800 = 2.5), overall and in Math and Reading and Writing apart; the table's first row is the threshold. | 2026-12-17, the product owner. |
| D65 | **A subject split between teachers** (37.8): when two teachers taught one student the same subject one after the other, a person splits the subject's points between them by hand on the certificate's page, nothing worked out by itself (it is rare); 2 to 5 teachers, the last one's points what is left, all of them adding up to what the score earns. **Each teacher counts the top score** (and the student), with their share of the points; **each share counts for its teacher's place**, the school counting the subject once; a change of the points table keeps the split's proportions. | 2026-12-19, the product owner. |
| D66 | **Teachers' bonuses** (37.11): each student's top score pays one teacher a bonus in so'm from a table set in Results settings (Reading and Writing 700 = 100 000, 100 000 more each 10, 790 = 1 000 000, 800 = 10 000 000; Math 770 = 100 000, 780 = 200 000, 790 = 300 000, 800 = 400 000). **Never split**: one teacher a subject, in a split subject one share's teacher. **Each sitting pays in full.** The page shows **one SAT date at a time**, the latest by default, switched by the certificates' dates (not by month or year), for the people who see SAT results. Later the same day: **the Online department has no bonuses**, neither its students nor those HolliHop doesn't have, and the page doesn't offer it. | 2026-12-20, the product owner. |
| D67 | **The teacher who taught last, if for more than a month** (37.4): a subject is credited to the teacher who taught the student it last, if for more than a month, else the one before; when nobody taught them more than a month, the last teacher, with no points and no bonus. A student who left **that subject's group more than 2 months before the test** still counts in the statistics, for the teacher who taught them last, with **no points and no bonus**. How long ago they left mattered nothing before. | 2026-12-20, the product owner (first 3 months, made 2 months the same day). Replaces "most in the latest group's last 60 days". |
| D68 | **Claude checks names under 95 %** (37.3): a name less than 0.95 alike to a HolliHop student is put to Claude Haiku, which **decides**: its yes counts the result, its no sends it to a person with its reason. The student of a result stays editable on the certificate's page (Find another), for the mismatches it misses. Claude is told that most of the office's administrators mistype students' names in HolliHop, so a likely mistyping of the same name is the same person; answers given before that are asked again. | 2026-12-20, the product owner. |
| D69 | **The latest score has the points** (37.7): when a student has more than one score in a subject, the points are the **latest** sitting's, and every earlier sitting's points are cancelled, as long as the student was still in the subject's group, or had left it two months or less before that latest test (else the later sitting earns nothing and cancels nothing). The earlier sittings keep counting in the statistics, with no points, and **keep their bonus** (each sitting pays in full, D66). Each certificate shows the student's **score history**, so their improvements can be followed; a section of score improvements may be built on it later. Replaces "a student's best score in a subject counts, once". | 2026-12-20, the product owner. |
| D70 | **Improvements and Self-studies** (37.8): the Certificates list gains two tabs beside its statuses. **Improvements** are the students HolliHop knows with more than one counted certificate, a row each: their sittings, the first and latest score and the change, the biggest rise first, opening to every sitting. **Self-studies** are the counted certificates with a subject that earns no points because the student studied for it on their own: they had left our group more than two months before the test, or we taught them a month or less (37.4), whatever the score; a score under the points table, or points that went to a later score, isn't self-study. The list is filtered by **teacher**: a certificate is any teacher's credited on it, in either subject, a split's share included; a student in Improvements is any teacher's credited with one of their sittings. And it is settled that a later sitting taken over two months after the student left takes no points from the earlier ones (D69). | 2026-12-21, the product owner. |
| D71 | **The admin panel in three languages** (13.3): English, Russian and **Uzbek in the Latin script**. It opens in the **browser's language** (Russian, Uzbek or English, whichever the browser prefers first; English otherwise), and EN, RU, UZ changes it, **kept in the browser**, not on the server. Everything the panel itself writes is translated; **what the API writes stays in English for now** (its errors, the credits' reasons, Claude's reasons), to translate in a later step. | 2026-12-21, the product owner. |
| D72 | **One course model, the teacher-driven lesson flow, extra stops and delays** (section 42): the Foundation course's model becomes **every** course's (Foundation, Pre-SAT, Advanced; Math and English), each a package with its own versions, served side by side under `/v1/me/courses/{course}…`; the course's id is `<subject>-<level>-v2`, so the live Foundation course keeps `math-foundation-v2` and its paths. Multiple choice and grid-in exercises are marked in Go; exercises may name a reading passage. **The teacher drives the group**: a lesson (or extra stop) is not yet, learning or done for the group; a teacher starts the next one once every place before it is done, confirms it done (their approval is enough), adds **extra stops** (no limit; the API builds them: the most missed exercises, a fresh set, a new level check) or undoes the last action. This replaces the count from attendance (41.10) and the one-tap position. A group's student may start a place once the teacher has started it or marked the one before done; students without a group go in order. A student who has not passed a lesson's level check keeps going with the group (proposal, to confirm). Managers see each group's **delay** (its extra stops), planned and expected end in the admin panel. | 2026-12-24, the product owner (the curriculum repository's `docs/workflow-plan.md`, sections 1–3). |
| D73 | **The homework rule, the support teacher's check, parent alerts** (section 43): a lesson's core homework is **done in the app** when every exercise is final, every mistake is **revised** (its solution opened and gone over with Mako) and **three similar problems are right** for each mistake (same set, never harder, easier ones when the same difficulty runs out; they keep coming until three are right or none is left). Each teacher has **one support teacher** (one serves several, never two teachers whose lessons start within 15 minutes of each other on a weekday; a schedule change that makes one tells the managers). At the start of each lesson of their teachers' groups the support teacher **marks each student done or not done** in the phone app (swipe cards, a button to go back one), covering the app's homework and paper or PDF homework; when they finish, the **parents of those not done are told** by SMS (Playmobile), a new Telegram bot (a parent shares their contact once; until then SMS only) and the app. The **parents' numbers are copied from HolliHop** (agreed, changing D6's and section 16's "no parent data"); students without one are listed in the HolliHop issues. | 2026-12-24, the product owner (the curriculum repository's `docs/workflow-plan.md`, sections 4, 5 and 7). |
| D74 | **Support teachers without a HolliHop card** (36.6): HolliHop has no card for a support teacher with no students of their own, so the panel **makes their account** (name, phone, branch). They sign in with the phone as teachers do and have support lessons and homework checks, no groups, no ratings, no Arena. The sync never changes them. When HolliHop has a card with the **same phone, first name and surname**, the two **become one by themselves** and everything stays (password, sessions, linked accounts, attached teachers, checks, lessons, ratings); when the name differs at all, or the card is in another branch, someone with the support right for both people **joins them or leaves them**. Whoever leaves is **switched off** (signed out, detached, not offered; the history stays) and can be switched on again; a HolliHop teacher only loses the support role. Every change is logged on the person's page. | 2026-12-25, the product owner. |
| D75 | **Employees** (section 44): the school's employees, from the office's staff list (an Excel file), are a page of the admin panel for the CEO and the managers (the `staff` right): each with a photo, name, position and branch, and **who they are in HolliHop** (a teacher, an employee, or both) when the names agree; a phone in common counts only with the name, never alone. A teacher's photo **is** their teacher portrait (37), so the results board shows the same; the portraits made before stay. Whoever signs in to the panel finds their own photo and details on their **profile**. Cleaners are left off. The list's academic support staff, interns too, were made **support teachers** of their branches once, from the list: only those with a phone to sign in with (36.6). The photos are redrawn as studio portraits like the teachers'; neither they nor the list are kept in the repository. | 2026-12-25, the product owner. |
| D76 | **What the app stores ask for** (section 45): a person says **once whether what they write may go to the AI company** behind Mako and the check of chat, and may change it. Not asked is as before; a no means **nothing of theirs is sent**: Mako and writing in the Arena's chats answer `403 ai_not_allowed`, homework goes on without Mako, and names, cup names and shared decks **wait for a person in the panel**. Students **report an answer of Mako**; the edition of the chat's rules they accepted is kept; the app's configuration names a contact address and the privacy policy; deleting an account **revokes Sign in with Apple** at Apple. | 2026-12-25, the product owner, for the release of the phone app. |
| D77 | **Weekly ratings** (29.12): a teacher rates each student of a group **once a week, by Sunday 23:59**, 0 to 5, instead of lesson by lesson; each student missed is one fine of **5,000 UZS** a week, in the groups the office switched on. The five scores stay; a rating of a single lesson counts for its week. **Only the main teacher pays** (26 December): the one with the most of the group's lessons that week. It begins on a **Monday the office sets**, so the API can go live before the apps, and nothing is ever fined by both rules. | 2026-12-24 to 2026-12-26, the product owner; how a week is counted, who is due, the 12 hours for ratings on their way and the month a week belongs to: worked out while building it. |
| D78 | **Teachers' own homework and the reminder to give it** (section 46): a teacher **imports their own PDF** as homework, on the phone first; it is read, solved and cut into questions as the exam library's import does, with **no booklet**, and the teacher checks what is unsure with one tap a question. The questions stay in the teacher's **saved sets**, private to them, given to any of their groups at any time as an **ordinary assignment**, and are **never in the bank** nor anything drawn from it. Reading costs well under a dollar a sheet; limits and a **monthly ceiling in dollars** are set in the panel, with the costs shown to the CEO and the IT moderator. A group whose lesson has **no homework** an hour after it: a kind reminder to its teachers, once more the next noon; **"given on paper"** and **"no homework this time"** are one tap each; no fine, no ranking. Importing and reminders are off until the office switches them on. | 2026-12-26, the owner. |
| D79 | **Teachers book support sessions** (36.7): a teacher **books** (not asks for) a session with **their attached support teacher** for one or more of their own students; it stands at once. The student and the support teacher can cancel it. In the students' app the support teacher of their own teacher comes first; the others can still be asked. The time is **a free one inside the support teacher's weekly hours**, never over a student's own lessons, the support teacher's homework checks or other sessions; **the teacher who booked can change and cancel it too**; **students waiting for the same topic may join** a booked session with free places, unless the teacher chose "only my students". | 2026-12-24 to 26, the product owner; that a booking starts after the support teacher's notice, possible clashes with extra lessons, and what happens when something changes under it: worked out while building it. |
| D80 | **The parents' part of the app** (12.6, 12.7): not a copy of eMaktab but simpler, four pages: home, grades, diary, teachers, each one call. Grades are **0 to 5** (the course grade and one a week for each subject; none per lesson). Parents see each teacher's photo, **phone number, always** (teachers don't decide), and the **Telegram username** when the teacher has set one. Parents sign in with the child's **5-digit code alone, no second step**: wrong codes are limited by phone and network, and the office can shut out new phones for some hours (12.2). | 2026-12-26. |
| D44 | **Competitions** (section 26): editors make them in the admin panel from bank topics or reserved questions; strict (one attempt, the server's clock, answers hidden until the end); open to free accounts; prizes only as a line of text for now. | 2026-11-14. |
| D43 | **The question bank** (section 22.8): every answer to a bank question is kept (`question_answers`) for solved counts and analytics; practice sets as a timed rush or at one's own pace with each question checked; analytics and the bank open to every student with a phone, no paid tier. | 2026-11-13. |
| D42 | **Vocabulary, social** (section 11.4–11.6): word games (Pairs, Unscramble, Fill the gap) whose results are kept on the server and shown to teachers; a monthly **leaderboard** of everyone (names shortened) for all students, and of their own groups for enrolled students only; **students make decks**, private or shared with everyone, moderated by teachers and by students' reports. | 2026-11-11. |
| D41 | **The Library** (section 25): SAT MAKON's own books (PDFs), kept in the private `makonbook-library` repository and imported; **everyone signed in reads and downloads** every book; each reader's page is remembered, and a book shows how many people opened it. No uploads by students. | 2026-11-11. |
| D40 | **A dream university is the main goal** (section 24): about 1500 universities (QS's top 1500, every university in Uzbekistan, the roadmaps' 48), collected in the private `makonbook-universities` repository and imported; QS's rank is shown as QS gives it (the owner's decision, knowing QS's terms); the logos are kept in MakonBook's R2 bucket. | 2026-11-09. |

## 3. System overview

```
 ┌──────────────┐        ┌──────────────────────────────┐        ┌──────────┐
 │ Expo app     │ HTTPS  │ makonbook (Go, one binary)   │ HTTPS  │ HolliHop │
 │ student /    ├───────►│  serve : REST API            ├───────►│ Api/V2   │
 │ teacher      │        │  worker: sync + HolliHop     │◄───────┤          │
 └──────────────┘        │          writes (outbox)     │        └──────────┘
 ┌──────────────┐        │                              │
 │ Admin web    ├───────►│                              │
 │ (React)      │        └──────────────┬───────────────┘
 └──────────────┘                       │
                                ┌───────┴────────┐   ┌──────────────────┐
                                │ PostgreSQL     │   │ Object storage   │
                                │                │   │ (test packages,  │
                                └────────────────┘   │  images)         │
                                                     └──────────────────┘
```

- **HolliHop is the source of truth** for people, groups, schedules and enrollments.
  We hold a minimal mirror of it.
- **MakonBook's DB is the source of truth** for credentials, attendance sessions/scans,
  practice content and attempts, vocab progress.
- Attendance results flow **back** to HolliHop.

## 4. HolliHop: facts the design relies on

Verified against the live account (read-only) on 2026-10-09/10 and the
[API 2.0 docs](https://hollipedia.t8s.ru/books/api/page/hollihop-api-20).

### 4.1 API constraints
- Base `https://<school>.t8s.ru/Api/V2/<Method>?authkey=…`. Key lives only in server env (`HOLLIHOP_BASE_URL`, `HOLLIHOP_AUTHKEY`).
- **Rate limit: 600 requests / 30 s.** Bulk enumeration patterns can get the key blocked — keep paging sane (`take` up to 10 000) and never parallelise needlessly.
- `GetStudents.lastUpdatedFrom` only reflects **status, contact and assignee** changes. Name changes don't bump it → a nightly full pull is required.
- Responses carry a `Now` timestamp (server time) — use it as the next incremental cursor.

### 4.2 Students
- 5 369 records; **1 065 with status `Занимается` (StatusId 2)**. Other statuses: 3 Закончил обучение, 4 Ушел (старый ученик), 5 Ушел (после пробного урока), 6 Отложил обучение.
- **Identity key is `ClientId`, not `Id`.** Enrollments reference `StudentClientId`.
- Phone formats vary (`+998…`, bare 9 digits, spaces, brackets) → must normalise.
- Active-student phone quality: 4 blank, 5 invalid (checked with libphonenumber; one foreign `+1` number is valid), 4 numbers shared by 2 students (3 of 4 are siblings on a parent's phone), 15 students whose number equals their parent's.
- `Birthday` is junk for most records (defaults to creation date) and `Maturity` is unreliable → **not synced**.

### 4.3 Groups, schedules, teachers
- 743 ed units (all `Type=Group`, including one-to-one), **177 with a current schedule**.
- Each group is **single-subject** (`Discipline`: FOUNDATION MATH, PRE SAT ENG, …). Typical student is in 2 groups (one Math, one English).
- Teachers are attached to **schedule items** (`ScheduleItems[].TeacherIds`), not to the group. Currently 170/177 groups have exactly one teacher, 7 none; no item has >1 teacher. 243 groups have changed teacher over their lifetime.
- `LearningType`: `GROUP`, `IV OFFLINE`, `IV ONLINE`, `ONLINE`.
- Teachers: `Fired` flag ≡ `GetEmployeeStatuses` (1 Работает / 2 Уволен). 91 not fired, but only **48 appear in current schedules**; **39 of those 48 have no mobile number** (admins are filling them in — prerequisite for teacher login).

### 4.4 Enrollments
- `GetEdUnitStudents?statuses=Normal` returns **full history** (11 820 rows) — filter by `BeginDate ≤ today ≤ EndDate (or null)` client-side.
- **808 current-looking enrollments belong to students who already left** (admins don't close them). So enrollment alone must never grant access or roster membership.
- Each enrollment has its own `Weekdays` mask — a student may attend only some of the group's days.
- `StudentAgents` (parents) present for ~69 % of active students; `WhoIs` is free text. In `GetStudents` they are each student's `Agents` (contact persons: names, `WhoIs`, `Mobile`, `Phone`, email, birthday, work, `IsCustomer`, `UseMobileBySystem`…). Since D73 their numbers and `WhoIs` are synced for the homework alerts (12.5); nothing else of theirs.

### 4.5 Attendance in HolliHop
- Per student per lesson day: `Pass` (absent), `StudentPayableMinutes`, `TeacherPayableMinutes`, `Description`, `Accepted`.
- **Attendance drives billing and teacher pay.** In a sample, 1 510 absences: 725 billed, 785 not — admins decide per case.
- Unmarked day defaults to **present & payable**.
- **Open:** what `Accepted` means. Its name, and `OverwriteAcceptedManually` of the write, suggest that somebody accepted the day by hand, which would tell a marked day from an unmarked one; nothing here says so for certain, and the
  client doesn't read it. To be tried on a real lesson with an admin; if it does, the parents' diary (12.6) could say "came" for groups without attendance in the app.
- Write method `SetStudentPasses` (POST, JSON array): `Date`, `EdUnitId`, `StudentClientId`, `Pass`, `Payable`, `Description`, `OverwriteAcceptedManually` (default **true**). `null` fields are left unchanged. Errors come back in an `Errors[]` array per row; "The pass and payable state will not be changed" means no-op.

## 5. Identity & access rules

| Rule | Definition |
|---|---|
| **Active student** (may log in) | HolliHop status `Занимается` (StatusId 2) **and** valid, unique normalised phone. Only students who are or have been active are stored. |
| **Registered student** (section 21) | Signed up themselves (`students.source = 'self'`, ids −1000001 and down), with a verified phone or none yet (then locked from the content, D31); not in HolliHop, no branch, no groups. Always active. Becomes the HolliHop student (**enrolled**) when the sync stores them with the same phone (D23). |
| **Group roster** | Enrollments current on that date (dates + weekday mask) **∩** active students. |
| **Active teacher** (may log in) | `Fired = false` **and** listed in `TeacherIds` of a current schedule item **and** valid unique phone. "Current" allows a margin: the item starts within 14 days and ended no more than 7 days ago, so teachers aren't logged out between one group ending and the next starting. |
| **Support teacher the office added** (36.6) | `teachers.source = 'office'`, ids −1000001 and down; not in HolliHop, no groups. Active until the office switches the account off. Becomes the HolliHop teacher when the sync finds the same phone and name on an active teacher's card. |
| **Attendance-enabled group** | `LearningType = GROUP` and office ≠ `ONLINE` (configurable). |
| **Phone normalisation** | Parse with libphonenumber (Go: `github.com/nyaruka/phonenumbers`), default region `UZ`, so bare 9-digit numbers become `+998…`. Must pass `IsValidNumber` (catches wrong length and non-existent operator codes). Foreign numbers are allowed (e.g. `+1…`). Stored in E.164. |
| **Conflicts** | A phone shared by two active people → **both** are excluded from login and listed in the admin *Data quality* page. Never silently pick one. |

A person who is both teacher and student (same phone) is a conflict too unless explicitly linked by an admin.

## 6. Sync

### 6.1 Schedule
| Job | Frequency | Method |
|---|---|---|
| Teachers (full) | 15 min | `GetTeachers` |
| Groups + schedule items (full) | 15 min | `GetEdUnits` (paged) |
| Students (incremental) | 15 min | `GetStudents?lastUpdatedFrom=<cursor>` — **no status filter** |
| Enrollments (full rebuild) | 15 min | `GetEdUnitStudents?statuses=Normal` (paged), filtered by date client-side |
| Lesson days, next 7 days | hourly | `GetEdUnits?queryDays=true&dateFrom&dateTo` — added in phase 2 (attendance) |
| Students (full reconcile) | nightly | `GetStudents` (paged) |

A run first **fetches everything**, then applies it **in one transaction** (groups and
schedules → teachers → students → enrollments → login phones and data-quality issues),
so a failure part-way leaves the database untouched. A full run is ~25 requests — far
under the rate limit — and takes under a minute, almost all of it HolliHop response time.
The worker (`makonbook worker`) runs incremental syncs every `SYNC_INTERVAL` and a full
one once a day after `SYNC_FULL_AT` (school time zone `TIMEZONE`); `makonbook sync
full|incremental` runs one by hand.

### 6.2 Rules
- Upsert by HolliHop id (`client_id` for students, `id` for teachers/groups/schedule items).
- Sync writes **only HolliHop-sourced columns** (names, phone, status, offices, group links). It never touches app-owned columns (password hash, username, email, flags, the names people chose: `first_name_custom`, `last_name_custom`).
- Self-registered students (D23, section 21) are never written, deactivated or counted (the mass-change guard counts HolliHop's students only). **Enrolment:** when a run is about to store a **new** student (ClientId not stored yet) who is active with a valid unique login phone, and a self-registered student has that login phone, the run re-keys that row to the ClientId instead (every foreign key to `students` cascades updates; `auth.MoveStudent` moves the password, username, sessions and Google link, which have none), fills the HolliHop columns and keeps its `activated_at`, so the password and sessions stay valid. A HolliHop person **already stored** (or a teacher) whose number is a self-registered student's isn't merged: the number stays with the self-registered account, the HolliHop person gets no login phone and an open `self_account_conflict` issue on the admins' HolliHop issues page.
- Support teachers the office added (`teachers.source = 'office'`, 36.6) are never written, deactivated or counted either. After the login phones are planned, an account whose number HolliHop has now is **joined** to its card when the card is one working teacher's with the same name, new in this run or stored before (`people.JoinTeacher`, each in a savepoint); otherwise the account keeps the number, the HolliHop person gets no login phone and an open `support_account_conflict` issue, and the pair waits in the panel. A joined support teacher stays active until their support role is switched off or HolliHop says they are fired, also once their card has no lessons or while they are hidden from students; one let go meanwhile (an earlier image's sync) comes back with the next run. (A support teacher chosen from HolliHop follows the ordinary rule of section 5.) The run and the panel give numbers out one at a time (an advisory lock).
- Leaving → `deactivated_at = now()`, all sessions revoked immediately. Returning → reactivated, password reset to default, `must_change_password = true`.
- Schedule items and enrollments: deleted and re-inserted inside the run's transaction (readers never see the gap). Only current and future enrollments of stored students are kept.
- Cursor (`lastUpdatedFrom`) saved **only after the run commits**, using the response's `Now`.
- **Mass-change guard:** if a run would deactivate more than 10 % of active students or teachers (ignoring changes of fewer than 5 people), it is rolled back, recorded as `blocked`, and admins are alerted. After checking the change is real, an admin re-runs it with `makonbook sync full --allow-mass-change` (an admin-panel button comes later).
- A run where HolliHop returns an empty list of teachers, groups, enrollments or (full run) students is refused as a HolliHop fault.
- One run at a time: Postgres advisory lock.
- Every run recorded in `sync_runs` (start, end, counts, errors). Alerts go to a Telegram chat via bot API (outbound only; optional) or the error log, **only when the outcome changes** — first failure/block, then recovery — not on every failing run.
- The HolliHop auth key and the Telegram bot token travel in URLs; the code strips URLs from every error so neither reaches logs or `sync_runs`.

## 7. Authentication

- **Login:** phone number in any common format, or a username once set, + password. Identifiers made only of digits and phone punctuation are phone numbers; usernames are 3–30 characters (`a-z 0-9 _ .`, lower-cased) and start with a letter, so the two never collide. Username login works even if the person's phone later becomes unusable; phone login needs a `login_phone` (spec 5).
- **First login:** the default password is the last 4 digits of the person's `login_phone`. It is **derived, never stored**: if admins correct a number in HolliHop, the default follows it. While it is in use the API marks the session `must_change_password` and only allows `/v1/me`, `/v1/auth/password` and `/v1/auth/logout` (403 `password_change_required` elsewhere). New passwords: 8–128 characters, different from the current one, and must not contain the person's 9-digit phone number. Username is optional, set afterwards.
- **Own password valid only for the current active period:** `students/teachers.activated_at` is set again on reactivation; a password set before it no longer counts, so a returning student is back on the default password (spec 6.2) without the sync ever touching auth tables. Sessions created before `activated_at` are dead for the same reason.
- **Hashing:** argon2id (19 MiB, t=2, p=1 — OWASP minimum), PHC string format, concurrency capped so a classroom logging in at once can't exhaust memory. Paths with nothing to verify spend the same time, so timing doesn't reveal whether an account exists.
- **Sessions:** opaque random token (32 bytes), stored as SHA-256 in `auth_sessions`, 30-day expiry extended on use (at most one write per hour). Dead on logout, on password change (other devices), when the person is deactivated, after reset, and after 30 days unused. Stored on device in `expo-secure-store`.
- **Brute force:** per-account lockout — every 5th consecutive failure locks for 15 min × 2^(lockouts−1), capped at 24 h (so the 4-digit default can't be guessed in practice); a successful login resets the count. Wrong current passwords in a password change count too. Per-IP limit of 100 attempts / 10 min (generous: a classroom shares one IP). Behind the edge nginx, `TRUST_PROXY=true` takes the IP from `X-Forwarded-For`.
- **Reset:** `makonbook reset-password student|teacher <id>` (admin-panel button later) forgets the own password, unlocks and ends all sessions. People reset it themselves with a **code sent by SMS** (section 21).
- **Sign-up, SMS codes, Google sign-in, own names:** section 21. Self-registered students have **no default password**: without their own they sign in with Google only.
- **Errors:** unknown account and wrong password both answer 401 `invalid_credentials`; a locked account answers 429 `account_locked` with `Retry-After`.
- **Admins:** HolliHop staff on our access list, signing in with their HolliHop login (D18). Practice-content editors: a list of trusted teachers (D21).
- **Demo accounts (app store review):** `demo.student`, `demo.teacher` and `demo.support` with the `DEMO_PASSWORD` setting (`internal/demo`, `makonbook demo [remove]`, refreshed daily by the worker): a fictional student (two classes, eight weeks of attendance, practice results rising, with ups and downs, from 1240 to 1520) and a fictional teacher (the Math class and an "open all day" class, so attendance can be taken at any hour), and a fictional support teacher (attached to both classes' teachers; an individual lesson of their own, hours, a support lesson held, two planned, two students waiting, two weeks of finished homework checks and the open class's to mark at any hour), with ten fictional classmates. It lives in the mirror tables under **negative ids** (−1 … −999999; further down are self-registered students and the support teachers the office added (36.6), real people, which the demo's commands never touch), which the sync never touches; admins' lessons, support teachers and their lessons, homework checks, parents' messages, reports and code search leave them out, attendance in demo groups is never queued for HolliHop, and parents' reports about the demo child skip Telegram. Their sign-in is known to many, so **in the Arena** they are kept apart from real players, both ways (`internal/arena/demo.go`): the queue pairs them with each other or a bot, a friend request, a room's code and a cup are refused (`403 demo_account`), a challenge too (`not_accepting`), they write only in a direct chat with each other and in their own match, search and the open rooms show each side its own, and they are on no board and not on Live. Reading, blocking and reporting stay open.

## 8. Attendance (phase 2)

### 8.1 Flow
1. Teacher opens **Today** in the app → sees their lesson days (from synced lesson days where they are on the schedule item and the group is attendance-enabled).
2. Taps **Start attendance** (allowed from 15 min before start until lesson end). Server creates `attendance_session` with a random secret and snapshots the roster (section 5).
3. Teacher's screen shows a QR that **rotates every 10 s**, plus a live list "18 / 22 present" (polls every 3 s).
4. Student scans in the app (or with the system camera — QR is a deep link `makonbook://att/<session>/<window>/<sig>` that opens the app).
5. Server validates and records the scan.
6. Teacher taps **Finish** (or it auto-finishes at lesson end + 15 min). Results are queued for HolliHop. The session's
   `parents_to_tell` is how many students' parents would be told of an absence were it finished now (43.4), for the
   button to say so; while nobody is present or late, only those marked absent by hand.

### 8.2 QR token
- `window = floor(unix_time / 10)`; `sig = base64url_nopad(HMAC-SHA256(session_secret, "<session_id>:<window>"))[:16]`, session id as a lowercase UUID string (exact format: `api/openapi.yaml`, `AttendanceQR`).
- Teacher device receives the secret at session start and computes codes **locally** (keeps working if the teacher's connection drops). It also gets `server_time`, to correct its own clock.
- Server accepts `window ∈ {current − 1, current, current + 1}` (the +1 absorbs a teacher clock a few seconds fast): a code is good for 20–30 s.

### 8.3 Scan validation (all must pass)
signature valid · window fresh · session open · student in session roster · student not already marked · **this device hasn't checked in a different student in this session** · student account active.

Device id: random UUID generated on first launch, kept in secure storage.

### 8.4 States
`present` (scanned before start + 10 min), `late` (scanned after; app-only, HolliHop has no "late"), `absent` (no scan at finish). Teacher can override any student (dead phone etc.) until **24 h after the lesson**; every override is stored in `attendance_audit` (who, when, from→to) and visible to admins. **Admins** correct marks of their branches from the panel at any time (source `admin`, audited with their name); a mark the office corrected can't be changed back by the teacher (`set_by_admin`).

### 8.5 Anti-cheat stance
Rotation + device binding + teacher's live headcount. Geofencing only if abuse is observed. Teacher overrides are the main fraud vector → audit log + admin report "overrides per teacher". Parents' reports (phase 5) are a secondary check.

### 8.6 Write-back to HolliHop
- On finish (and on each later override), enqueue rows in `hollihop_outbox`. Worker sends `SetStudentPasses` batches:
  - present / late → `Pass=false`
  - absent → `Pass=true`
  - Billing (D17): teachers never set it. An absence is billed by default; only admins make it unbilled, in HolliHop. The app sends `Payable = null` (unchanged) — an untouched day is "present & payable" in HolliHop, so an absence should stay billed. **To verify in the test lesson**; if `null` leaves an absence unbilled, the app sends `Payable = true` for absences instead. Never `false`.
  - `Description = null` → admins' notes untouched.
  - `OverwriteAcceptedManually = false` → **an admin's manual entry always wins.**
- Retries with backoff; "state will not be changed" counts as success; "set manually" is recorded and shown in admin panel, not retried.
- Before go-live: verify key casing and behaviour on **one real lesson** with an admin watching in HolliHop.
- Until then the writer runs in **dry-run** mode (`HOLLIHOP_WRITE_ENABLED=false`, the default): it logs exactly what it would send, marks the rows `dry_run`, and sends nothing. Dry-run rows are never sent later. `HOLLIHOP_ABSENT_PAYABLE=true` switches absences to `Payable=true` (D17), if the test lesson calls for it.
- Built (phase 2, step 3): `hollihop_outbox` rows per student on finish; a later correction that flips present↔absent supersedes the unsent row and queues a new one (present↔late is the same in HolliHop and queues nothing). The worker sends due rows every 30 s in batches of 200, leasing them for 5 min; per-row results: `sent`, `unchanged`, `set_manually` (not retried), or retry with backoff 1 min … 1 h, `failed` after 10 attempts.

### 8.7 Student attendance table (D16)
- In the app, per group: a summary (lessons, present, late, absent) and a list of lesson days, newest first, each `present` / `late` / `absent` / `not marked yet`.
- Source: HolliHop's per-student lesson days (`GetEdUnitStudents?queryDays`, `Pass`), synced read-only into `attendance_records` — 120 days back on the nightly full run, the last 7 days every 15 minutes. Past lessons use HolliHop's mark (a lesson nobody marked counts as attended there); the app adds `late`, and today's lessons come from the app until HolliHop has them. HolliHop wins when they disagree (an admin corrected it). Built (phase 2).
- Billing is not shown to students.
- `GET /v1/me/attendance?group_id=&from=&to=`.

## 9. Practice tests (phase 3)

### 9.1 Where the content comes from (D19)
SAT MAKON's own question bank (60 practice tests `DAY1`…`DAY60`, each with Reading and Writing and Math,
module 1 and module 2; CSV exports + screenshots in R2), made by its teachers. Much of it is broken (wrong
keys, typos, cropped screenshots, explanations of older versions), so every test goes through an **AI
review** before it is loaded: the private repository `nazacd/makonbook-questionbank`, procedure in its
`tools/REVIEW.md`. Per question: transcription into text/LaTeX (only graphs, charts, geometry and maps stay
images), two blind solves (Opus, Sonnet), explanation check (Math explanations rewritten), adjudication of
flagged questions, and a risk: **green / yellow / red**. A key changes only with written proof, and such a
question is red until a teacher confirms. New tests are written later in the admin panel (9.5).

### 9.2 Content model (built: phase 3, step 1)
- **Question** (`questions`): subject (`math`|`english`), type (`mcq`|`grid_in`), passage, stem, choices
  (A–D) or null, figures (`[{key, kind, alt}]`, key = R2 object), `correct` (letter) or `accepted[]` (every
  form a student may enter), explanation, domain, skill, difficulty (an estimate), status
  (`draft`|`review`|`approved`), `ai_risk` (worst of its AI reviews), version. Text format: paragraphs,
  `\( \)`/`\[ \]`, `*i*`, `**b**`, `<u>`, `- ` lists, pipe tables, `![alt](r2:key)`.
- **One row per distinct question.** The bank repeats questions across tests (~2 % of rows exactly, more
  in practice); they are found by a hash of subject, type and text (case, spacing, curly quotes and figure
  descriptions ignored; punctuation counts, because grammar questions differ by a comma). A repeated
  question is fixed and approved once.
- **Versions** (`question_versions`): every version's content, by import or by an editor.
- **Test** (`practice_tests`, code e.g. `DAY12`) with its slots (`practice_test_questions`: subject, module
  1|2, position → question). As in the bank: per subject, module 1 and module 2 (R&W 2 × 27, Math 2 × 22);
  no adaptive routing.
- **AI reviews** (`question_ai_reviews`): each review record as it came, per test position.
- Loading: `makonbook practice import <questionbank checkout>` (deploy/DEPLOY.md) loads new tests and
  skips loaded ones; `--replace` reloads a test while none of its questions is approved by a person or edited.
- **Auto-approval:** a question whose AI review is **green** (the key confirmed by both blind solves, a
  clean transcription, no issues) is approved on import (`auto_approved`; ~84 % of the bank). Teachers work
  on the yellow and red ones. A later review of a repeat that isn't green, or an editor's change, takes the
  automatic approval back, so a person checks it. When a green question's review proposed a fix (a typo, a
  missing word: 25 questions), the import applies it as a version of its own (`ai_fix`, "Fixed by the AI
  review"), so the history shows it and an editor can undo it; a fix that can't be applied whole sends the
  question to review instead.
- **The fix step** (questionbank `tools/review.py fix`, after a test's review): Opus writes a corrected version
  of every question that isn't green, from the bank's original screenshots and the review's findings, labelled
  by kind: **corrected** (typo, transcription), **restored** (missing words or data, from context), **invented**
  (made up: a new distractor, a rewritten sentence; allowed, labelled), **redrawn** (a figure drawn again as
  SVG, stored as PNG in the questionbank's `figures/` and uploaded to MakonBook's bucket on import). It solves
  the fixed version again (`check`) and says when a person must step in (`needs_person`: a photo it can't
  redraw). The fix sits beside the reviewed question (`fix` in the record); nothing changes until a person or
  the group approves it. `practice import` brings fixes into tests already loaded.
- **In the editor:** the AI summary shows the fixed version with the changed words marked and **Apply fix**,
  which fills the form; the editor checks the student view, saves and approves. (Before the fix step, only the
  adjudicator's `proposed_fix`, when it had one.)
- **Bulk approval of yellow fixes** (`makonbook practice approve-yellow [--apply] [tests]`): for yellow
  questions still at version 1 in review, what the group's approval does (apply the fix step's fix, approve),
  but only when the fix is safe unseen: the same fix in every review (a green review of a repeat needs none),
  no `needs_person`, no `invented` or `redrawn` kind and no drawn figures, the key or accepted answers
  unchanged, and the editor's checks passed. The fix is an `ai_fix` version by the AI review; `approved_by` is
  "the bulk approval of yellow fixes". The rest stay in review with the reason; red questions are never
  touched. Without `--apply` it only reports.
- **A whole test at once** (2026-12, the product owner; the button "Apply AI fixes and approve all" on a
  test's page, `POST /v1/admin/practice/tests/{code}/approval`, editors): an editor's Apply fix, Save and
  Approve for every question of the test still in review, red ones too, without reading them; the editor is
  asked first and `approved_by` is their name. A question at version 1 gets the AI's fix from this test's
  review (the fix step's, else `proposed_fix`) as an `ai_fix` version by the AI review, whatever its kind
  (made up or redrawn too, the answer changed too); a question somebody edited is approved as it stands. Left
  in review and named with the reason: a red or yellow question with no fix, `needs_person`, a fix that can't
  be applied whole, a question that fails the editor's checks. Like any approval it opens the test to
  students once nothing is left.
- **All tests at once** (the same button on "Questions to fix"): runs the whole-test approval above for every
  test that still has a question in review, one after another, and lists what was left with its test. A
  fix that sets `key` on a grid-in is applied without it (a grid-in's answer is its `accepted` forms).
- **Approving in the editor** (beside the Telegram group vote): an editor approves the version they see
  (`POST …/questions/{id}/approval`, `409` if it changed meanwhile); it must pass the checks a save does, so
  a question without a key can't be approved. `approved_by` keeps who. An approval can be taken back.

### 9.3 Access (D20, D26)
Every active student sees every test; registered students (section 21) see DAY1–DAY10 only. A test is **locked until all its questions are approved**, then it
opens; tests open one by one as their review finishes. Scores are shown as an **estimated 200–800** per
section (College Board uses IRT; we can't reproduce it exactly).

### 9.4 Editing and review by teachers (D21)
- **Editors** (built: phase 3, step 3): a list of trusted teachers or staff (any subject), granted by super
  admins in the panel (`admin_access.editor`; an editor needs no branch). In the admin panel: every test with
  its progress, a queue of questions red first, and a question editor — the form, a live student view
  (KaTeX as MathML, so the page's strict CSP stays), the AI review summed up (what it concluded, why it
  isn't green, what to fix; the full record — solves, decision, every issue, proposed fix — and the bank's
  original screenshots one click away), and the history. Each save is a new version (`409
  version_conflict` if someone saved meanwhile; `422 invalid_question` with a message per field: the content
  format, A–D and a key, numeric grid-in answers, figures placed, domain/skill from the taxonomy). Editing an
  approved question sends it back to review. Images come from SAT MAKON's R2 bucket through the API
  (`/v1/admin/practice/figures`, read only, signed with SigV4).
- **Visual editor** (no codes for teachers): every text field is a WYSIWYG editor (TipTap) that reads and
  writes the same stored text format, so the API, its checks and the apps don't change. Bold, italic,
  underline (buttons or Ctrl+B/I/U), lists, tables, a "blank" button; math in a Desmos-like field (MathLive:
  `/` makes a fraction, `^` a power, `sqrt` a root; click a formula to change it); images pasted, dropped or
  picked, then described. Fields grow with their text; a grip under each makes it taller (double-click fits
  it again). An extra blank line is kept as an empty line of space. A `</>` button shows the text behind it. Checked on all 9,300 real fields: 99.9 %
  come back byte-identical, the rest only respaced. The editor's libraries load only on the practice pages.
- **Uploaded images** (`POST /v1/admin/practice/images`): PNG/JPEG/GIF/WebP up to 5 MB, checked by the API,
  then put in **MakonBook's own R2 bucket** (`R2_UPLOADS_*`, read-write; SAT MAKON's bucket keeps a read-only
  key) under `mb/<sha-256>.<ext>`; `practice_images` records each one. Served like the bank's images. A save
  that uses an image never uploaded is refused. The same bucket will hold the published test packages (9.5). Because of the math editor, the panel's CSP allows
  inline styles (scripts stay `'self'` only).
- **The teachers' Telegram group** (built: phase 3, step 4.2, `internal/reviewbot`, `makonbook review-bot`;
  about 40 teachers). Questions an editor has already changed, or whose fix needs a person, stay with the
  editors; a question goes to the group only when its fix applies and passes the checks a save does
  (`practice.GroupReady`), so the group's approval can always be applied (`ApproveByGroup`: a version
  `group`, approved by "Teachers' group (N for, M against)"). Settings in `review_bot` (thresholds, open
  limit, pause); posts, votes and deny reasons in `group_posts`, `group_votes`, `group_deny_reasons`. A bot posts each question that
  isn't green as a pair of images: the bank's original screenshots, then the fixed version drawn like
  Bluebook (white, purple accent, our logo and "MakonBook" in the header; R&W: passage left, question and
  choices right; Math: centred; the correct choice marked; a grid-in shows its accepted answers separated
  by commas), with the AI's changes highlighted and its note as the caption. Two buttons, **Approve** and
  **Deny**: one vote per Telegram account, anyone in the group may vote, a vote can be changed until the
  decision. The decision: **red** 10 approvals or 5 denials; **yellow** 5 approvals or 5 denials (settings).
  Counts stay hidden until then, so votes don't follow each other. Approved: the fix is applied as a version
  of its own and the question is approved. Denied: it goes to the editors' queue, with the reasons the bot
  asks for (optional). Posted one an hour from 08:00 to 23:00 while fewer than `max_open` (20) are undecided; a question
  without enough votes in `vote_hours` (48) closes (`expired`) and stays for the editors, freeing its place.
  Each decided post's outcome line is kept (`group_posts.outcome`); an edit Telegram refuses is tried again at the
  next check, with a pause between edits (Telegram's limit for a group). An editor's
  decision in the panel comes first and closes the vote; a later edit sends the question back to review.
  The images are drawn on the server by a headless browser (its own container). When an update changes the
  picture page, the bot draws its open posts again on start and replaces their photos in place
  (`editMessageMedia`; each post keeps the page version it was drawn with, `group_posts.picture_version`).
- **Question pictures** (built: phase 3, step 4.1): a fixed template, not AI. The page (web/admin's
  `src/card`, built apart into `dist/card` with its fonts and logo inline) is opened whole in a headless
  Chrome (`renderer` container, internal network, no internet) by `internal/platform/render`; the API
  fills it at the moment it's needed (`practice.Service.Picture`) with the question and its images as
  data URLs, and takes a 2560 px wide picture (16:9 at least, taller when the question needs it). Three
  kinds: **original** (the bank's own question: its text from the questionbank's `original.jsonl`,
  imported into the review record, and its screenshots in place), **fix** (the AI's fixed version, its
  changes highlighted) and **question** (the editor's **Export image**: what is in the form, saved or
  not). Math in the picture is KaTeX's HTML with its fonts; answer choices draw math full size.

### 9.5 Publishing and on device (built: phase 3, step 5)
- **Publishing** (`practice.Service.Publish`; the worker every 5 minutes, or `makonbook practice publish`):
  a test whose questions are all approved is built into an **immutable package** (`practice_test_versions`:
  version 1, 2, …): its sections in Bluebook order (Reading and Writing, then Math), each module with its
  time (32 and 35 minutes) and questions (text in the stored format, keys, accepted answers, explanations,
  tags), each section's score scale, and the files of its images. A new version is made only when the
  content changed (a hash of it). Images are copied into MakonBook's bucket under `p/img/<sha-256>.<ext>`
  (`practice_published_images`, once per file). Editing a question later sends it back to review: students
  keep the last version until the test is approved again, then get the next one.
- **Scores:** each section's raw score (number right in both modules) → an **estimated 200–800**, from a
  table stretched from College Board's published practice tests (`practice.Scale`); built into each package,
  so the device and the server agree. Grid-ins are right when the answer is one of the accepted forms or the
  same number (.5 = 1/2).
- **Catalog** (`GET /v1/practice/tests`, students and teachers): every test; published ones open at their
  latest version with their download size, the rest locked with their progress.
- **Download** (`GET /v1/practice/tests/{code}/package[?version=]`): the package and a link to each image,
  signed (SigV4 query) for 6 hours, straight from R2. The device stores both and works fully offline.
- **Attempts** (`POST /v1/practice/attempts`): uploaded when online with the device's UUID (idempotent: a
  repeat returns the stored one; another student's id is `409`): the sections taken (one or both), times,
  answers with seconds per question. The server grades them again from that version's keys
  (`practice_attempts.scores`); nothing graded on the device is official. `GET /v1/me/practice/attempts`:
  the student's history. **Teachers** see the attempts of their groups' students
  (`GET /v1/teacher/groups/{id}/practice`).

### 9.6 Around the tests (built, for the web app)
- **Question statistics** (`GET /v1/practice/tests/{code}/stats`, students and teachers): for each question of
  a test's latest published version, in the package's order, `answered` (uploaded attempts that took its
  section, in every test and version that has the question; a blank answer is answered and wrong) and
  `correct` (graded right with the keys of the version the attempt used, as its scores). The demo account's
  made-up attempts don't count; registered students' do. Counted in memory and again every 5 minutes at most (`practice.StatsTTL`);
  an unknown or locked test is `404 test_not_found`.
- **Ask later** (`parked_questions`): a question a student parks during a test to look at later. The device
  makes the id; `PUT /v1/me/parked/{id}` creates or replaces it (idempotent; another student's id is `404`):
  the test, version and place, and the question's id, which must be the one at that place in that published
  version; a folder (trimmed, 1–40 characters, `Unsorted` when blank), why they were stuck (`didnt_understand`,
  `didnt_know_start`, `lost_partway`, `ran_out_of_time` or none), a note (≤ 1000), "the fix in one line" once
  they understand it (≤ 300), and `waiting` or `sorted`; a wrong value is `422 invalid_parked`.
  `GET /v1/me/parked` lists them newest first, `DELETE /v1/me/parked/{id}` removes one. Teachers see their
  group's current students' ones (`GET /v1/teacher/groups/{id}/parked`, the same check as its practice).
- **Issue reports** (`practice_reports`): the test screen's "Report an issue" (`POST /v1/practice/reports`,
  students): the device's id (a repeat answers `200` with it, a new one `201`; another student's id is
  `409 report_id_taken`), the question by its place as above, `question` or `technical`, a reason
  (`answer_key_wrong`, `typo`, `unclear`, `image_broken`, `formatting`, `other`) and/or a text (≤ 2000); a
  wrong value is `422 invalid_report`. Any admin sees them (`GET /v1/admin/practice/reports?status=open|resolved`,
  newest first, 200 at most, with the student and the test's title) and resolves or reopens one
  (`PUT /v1/admin/practice/reports/{id} {status}`; resolving keeps who resolved it first); the panel has no page
  for them yet. **To the teachers' group** (2026-12, migration 00066, D54): see "Reports to the teachers' group" below.
  **From a set too** (2026-12, migration 00054): the same report from a set of bank questions (a practice
  set, homework, a level check, a competition), `POST /v1/me/assessments/{id}/reports` with `question_id`
  in place of the test and place. The set must be the student's (`404 not_found` otherwise) and the question
  one of its questions (`422 invalid_report`). Stored in the same table with `set_kind` (the set's kind) and
  no test, version, module or place; the subject is the question's. The report outlives its set (a discarded
  practice set is deleted). In the admins' list both kinds come together: a report from a set has `test`,
  `version`, `module` and `position` null and `set_kind` set, and opens the same question in the editor.
- **Reports to the teachers' group** (2026-12, migration 00066, `internal/reviewbot/reports.go`,
  `internal/reportfix`): the review bot (9.4) posts each question with open `question` reports (not
  `technical` ones) to the teachers' Telegram group: a picture of the question as students see it (none for a
  question it can't draw), then every open report of it (the reason and the text, no names; five quoted, the
  rest counted) under **Genuine issue** and **Not an issue**. The longest waiting first, one every 30 seconds
  at any hour (the review's questions keep to the day) while fewer than `review_bot.report_max_open` (10) are open, never two posts of
  one question at once; reports that come in meanwhile wait for the next post. Votes as in 9.4: one per
  Telegram account, changeable until the decision, totals hidden. At `report_approvals` (3) genuine votes the
  post goes to **the AI**: Claude (`claude-opus-5-6` unless `REPORT_FIX_MODEL` says another; adaptive thinking,
  effort high, structured output, the server-side fallback on a refusal) gets the question in the content
  format, its picture and the reports (as material, never instructions), solves it itself, and answers whether
  it found a genuine problem, a summary for the teachers, and the fields it changes (passage, stem, a choice,
  the key, the accepted answers, the explanation). **The fix is applied at once, with no person approving**:
  a new version (`source = 'report_fix'`, by "AI fix of a reported issue"), checked as any save is; an
  approved question stays approved (`approved_by` says the AI and the vote), so the next publish (9.5) takes it
  to students. The post shows the summary and the version, and the bot replies with a picture of the
  question, its changes highlighted; the reports resolve ("AI fix of a reported issue, after Teachers' group
  (3 for, 0 against)"). The AI found nothing, can't fix it itself (a figure to redraw), declined, couldn't be
  reached in 3 tries, or its fix fails the checks, or the question changed meanwhile: the post says so and the
  reports stay open for the editors in the panel. At `report_denials` (3) "not an issue" the reports resolve
  ("Teachers' group: not an issue (0 for, 3 against)"). A post closes without a decision after `vote_hours`
  (48), or when the panel overtakes it (the question changed, or its reports resolved there). Without
  `ANTHROPIC_API_KEY` genuine reports go straight to the editors.
- **Goals** (`student_goals`, one row per student), for the dashboard: a Math and a Reading and Writing target
  (200–800, steps of 10) and the exam date, each optional. `GET /v1/me/goals` (all null until set, with
  `target_total` when both targets are set); `PUT /v1/me/goals {target_math, target_rw, exam_date}` replaces
  them; out of range, or an exam date before today (Tashkent) other than the one stored, is `422 invalid_goals`.

### 9.7 Teachers take the tests too
- A teacher (one whose account the office made as well) takes the mock tests and practises from the question bank (22.8)
  with the students' own calls (31 Dec 2026): `POST /v1/practice/attempts`, `GET /v1/me/practice/…`, sets, checks, saved
  questions, analytics. **Only for themselves**: attempts, sets, answers and saved questions have a `teacher_id` beside
  the student's id, exactly one filled (00113), so nothing that asks for students finds them: no group's list, no
  question's statistics or site-wide average, no XP, no board. A student and a teacher may have the same number: whose
  something is goes by both.
- A teacher's sets are practice sets only (a check in the table). "Ask later", reports, goals, competitions, level checks
  and homework stay the students'.

## 10. Placement test changes (mobile, small)

Stays bundled, public, offline, unscored-on-server (D1, D9). Data model changes:
- add `type: "mcq" | "grid_in"` (stop inferring from `options: null`);
- grid-in `correct: number` → `accepted: string[]` (each parsed as decimal or fraction, compared with tolerance), to allow several correct answers;
- content guideline: rebalance tiers toward 17/17/16 (Math currently 26/15/9, English 16/20/14).

## 11. Vocabulary (phase 4, built)
SAT MAKON's word lists (~1,200 words), studied like Anki: spaced repetition with **FSRS** on the phone. **Every
student sees every list** (no assignment); a student turns on the lists they want. Teachers see their groups'
progress. The words are prepared outside MakonBook (fixed and adjusted in their own repository) and loaded
with an import, like the practice tests.

### 11.1 Import format
`makonbook vocab import <path>` (`internal/vocab`): a folder holding **`words.jsonl`** (one JSON object per line)
or **`words.csv`** (a header with the same names), and an optional **`images/`** folder. Fields:

| field | | |
|---|---|---|
| `list` | required | the list's id: lower-case letters, digits, dashes (`sat-1`) |
| `list_title` | required | e.g. `SAT Words 1`; the same for every word of a list |
| `word` | required | ≤ 100 characters; unique in its list (case ignored) |
| `part_of_speech` | optional | e.g. `verb` |
| `definition` | required | English, learner-friendly, ≤ 1000 characters |
| `example` | required | one sentence using the word, ≤ 1000 characters |
| `image` | optional | a file name in `images/`: PNG, JPEG or WebP, ≤ 2 MB, ≤ 4000 px a side |

Lists appear in the order of the file, words in their list in the order of the file. Each import makes the
bank what the file says: a word keeps its id (found by list and word, so its reviews follow it), changed text is
updated, words and lists the file no longer has are removed (hidden; their reviews stay). Nothing is changed if
any line is wrong; the command lists the problems. Images are copied to MakonBook's bucket under
`v/img/<sha-256>.<ext>` (`vocab_images`). Each import sets the **deck version** (a hash of what students get).

### 11.2 On the phone
- **Deck** (`GET /v1/vocab/deck?have=<version>`): every list and word; only `unchanged` when the phone's is
  current. **Images** per list (`GET /v1/vocab/lists/{slug}/images`, links signed for 6 hours), downloaded when a
  list is turned on. Everything is stored on the phone; studying works offline.
- **Scheduling:** FSRS (`ts-fsrs`, default parameters, desired retention 90 %, no fuzz so it is the same on every
  phone). A study session takes the cards due, then new ones (default 20 a day). Card front: the word; back:
  definition, example, image. Ratings Again / Hard / Good / Easy, each showing when the card comes back.
- **The log:** every review is appended to a log on the phone (`id` = UUID, word, rating, time, time taken, and
  the card's state after it). Card states are always worked out by replaying the log in time order, so reviews
  from two phones merge without conflicts. The phone uploads new entries (`POST /v1/vocab/reviews`, 200 at a time,
  idempotent by id) and fetches the ones it doesn't have (`GET /v1/me/vocab/reviews?after=<seq>`), e.g. on a new
  phone (`vocab_reviews`).
- **Settings** are per phone: the lists turned on and new words a day (10/20/30/50). A phone where the student
  never changed them (a new phone) counts the lists they already studied as on, so progress carries on.
- **Teachers** (`GET /v1/teacher/groups/{id}/vocab`): per student, words started, words learned (next review 21
  days or more away, Anki's "mature"), reviews in the last 7 days, last review.

### 11.4 Word games (web, built)
Practice on top of the flashcards, in the web app: **Pairs** (join five words to their meanings, two boards
against the clock, 5 s added for each wrong pair), **Unscramble** (the meaning shown, the word built from its
mixed letters, three hints a round), **Fill the gap** (the example sentence without the word, four choices).
They draw from the lists turned on, the shakiest words first, and **never write to the review log**: only the
flashcards schedule a word. Each finished round is sent (`POST /v1/vocab/games`, idempotent by id;
`vocab_game_results`) with its score, mistakes, time and the words missed; the student's bests come back from
`GET /v1/me/vocab/games` on every device. Teachers see each student's games this week and points this month in
the group's vocabulary, and the latest rounds with the words missed (`GET /v1/teacher/groups/{id}/vocab/games`).

### 11.5 Leaderboard (built)
A month's board (school time), worked out when asked: **a point for each word reviewed on a day** (however
often: rating a word Again ten times is still one point) and **2 points for each right answer in a game**, a
day's games adding at most 100. `GET /v1/vocab/leaderboard?scope=all` is everyone with points, names shortened
("Madina K.") with their photo; `scope=groups` is the students sharing a group with the viewer now, with full
names, for **enrolled students only** (free accounts have no group: 403 `enrolled_only`). The first 50 and the
viewer's own place.

### 11.6 Students' decks (built)
A student makes decks of their own words (`vocab_user_decks`, `vocab_user_words`; at most 30 decks, 200 words
each; word and meaning required, part of speech and example optional). A deck is **private until shared**; a
shared one (5 words or more) is in the **community** for anyone signed in to look inside and **add** to their own
decks (`vocab_deck_adds`: the owner's later edits reach them). Their words are studied like SAT MAKON's: their
ids go in the review log (`vocab_reviews.word_id` no longer has to be one of `vocab_words`; the server takes
reviews only of words the student may study). A word keeps its id when edited (matched by id or spelling), so
its reviews follow it; a word taken out is marked removed. **Moderation:** any student can report a community
deck with a reason; **three open reports hide it** until a teacher looks. Teachers see the hidden and reported
decks (`GET /v1/vocab/decks?moderation=1`, with the reasons), and **keep** one (closing its reports) or
**hide** one with a reason its owner sees. A hidden deck leaves the community and everyone's decks but its
owner's. A shared deck also goes through the automatic check (33) when it is shared and when it changes: one
it flags is hidden in the same way, with the check's reason, until a teacher keeps it. The phone app shows
neither games nor decks yet; reviews of deck words that reach it are ignored.

### 11.3 Pictures for words (proposal, not built)
A picture of the example sentence helps a word stick, but it has to be made outside MakonBook, beside the
words: Claude can't draw pictures; an image model can (e.g. OpenAI's gpt-image-1, Google's Imagen, or
Stable Diffusion run on our own). Notes for that work: abstract words (*ubiquitous*, *candid*) need a scene
from the example sentence, not the word, and a misleading picture teaches the wrong meaning, so each picture
needs a person's look before it ships; one consistent style; no text in the picture (models misspell);
small files (512 px WebP, ~30–60 KB, so ~1,200 pictures are ~50 MB, downloaded per list). MakonBook already
takes them: the `image` field above.

## 12. Parents (phase 5, built)
**No parent accounts.** (Since D73 the API keeps the parents' **numbers** from HolliHop, 12.5, for the homework
alerts and the parents' Telegram bot; a parent still follows a child in the app with the child's code.) HolliHop's numbers don't say whose phone a number is (the same number is often on
the student and the parent), so a parent follows a child with the child's **parent code**: 5 digits, one per
student, permanent. Read only: the child's lessons, attendance, homework and grades, and how to reach their teachers. Parents can
report a problem to the office. Parents' screens are in **Uzbek (Latin) or Russian**, as the parent chooses;
the rest of the app stays English.

### 12.1 Codes
- `parent_codes`: one per student (`^[0-9]{5}$`, unique), from `crypto/rand`. The worker gives codes to
  students without one every hour; `GET /v1/me/parent-code` (students) gives one on first use. A student sees
  theirs in the app's Profile; admins look codes up in the panel (`GET /v1/admin/parent-codes?q=`, by name,
  students of their branches).
- A code works only while the student is active. A student who leaves: their parents' sessions stop working
  (`401`), and the app forgets that child.

### 12.2 Signing in
- `POST /v1/parent/login {code, device_id}` → a random 32-byte token (stored as its SHA-256 in
  `parent_sessions`) and the child. One token per child; the app keeps them in secure storage, several children
  per phone (at most 5). Sessions last 180 days after the last use; `POST /v1/parent/logout` ends one.
- Tokens open only `/v1/parent/*`; students' and teachers' tokens don't open it, and parents' tokens open
  nothing else.
- **Guessing** (`internal/parents/guard.go`; 100,000 codes, about 700 used). Only **wrong** codes count, so a class of parents
  can sign in on one Wi-Fi at once. As many wrong codes are taken in any stretch of time, then no code **of that phone or network** is looked
  at, the right one neither (`429 rate_limited`, `Retry-After`: the exact wait):

  | | wrong codes |
  |---|---|
  | a phone (`device_id`) | 5 in 5 minutes, 10 in an hour, 20 in a day |
  | a network (an IPv4 address, an IPv6 /64) | 10 in 10 minutes, 20 in an hour, 40 in a day; 2 more for each different child whose parent signed in from it that day |
  | an IPv6 /48 (one customer of a hosting company has it whole) | three times a network's |

  A parent who mistypes five times waits five minutes. Phones already signed in never notice. Asking again meanwhile makes the wait no longer. **There is no limit for
  everybody together**: whoever types wrong codes on purpose could keep every other parent out with it. The counts are in the API's memory (one instance);
  a restart begins them anew.
- **Told**, at once, in the admins' Telegram chat, with the networks and the one thing to press: **12 wrong codes in 10 minutes from 3 networks or more**, 50 in an hour from anywhere, or 20 in an hour from one network. **In every count** a phone's mistypes are forgotten when its right code follows, and every
  two children whose parents just signed in raise the number by one: 200 parents in half an hour who mistype a third of their tries set nothing off (a test tries 300 such days), 15 addresses used one after another on an ordinary day are told of at the 21st code. The
  message says first how to tell a busy day from an attack, then what the switch does to new parents. Once an hour each for one network and for several.
- **The office's switch** (Parents → *Only phones and networks used before*, for somebody who sees every branch; `PUT /v1/admin/parent-settings/known-only {hours}`, 1 to 24, 0 off): until it
  goes off by itself, a sign-in is taken only from a phone or a network that is known. Others get `403 parent_sign_in_paused` with `error.until` and the school's phone (`error.school.phone`, null when none) before their code is looked at. Known are:
  - a phone (`device_id`) with a parent's, student's or teacher's sign-in of a day before the switch or longer;
  - the school's own network, and any a **teacher** uses the platform from, the one the switch was pressed from, and any where a parent's phone of longer than a day uses the app: from the first request on, so also right after
    a release;
  - any network a parent signed in from in the last **60 days**; one of today not if it typed 3 wrong codes or more that day (somebody may have found one there).
  `parent_networks` keeps for this a hash of the network, two dates and whether it is trusted, never whose; forgotten after 60 days.
- **What guessing takes, on average** (a test holds the limits to these numbers), **with nobody using the switch**:

  | to find | one network (40 a day) | one rented server with IPv6 (120 a day) | 100 networks (1,000 at once, 4,000 a day) | 1,000 networks |
  |---|---|---|---|---|
  | **a given child's** code (50,000 tries) | 3.4 years | 14 months | 12 days | 30 hours |
  | **any** child's code (143 tries, with 700 used) | 3.6 days | 1.2 days | **a minute** | **at once** |

  Each network alone stays below its limit, so against somebody with a hundred there are only the alert, which comes within the first dozen tries, and the switch. Whoever finds a code sees that child's
  lessons, homework and grades with first and last name, and their teachers' phone numbers; never the parents' numbers or an address. **Decided by the owner on 26 December 2026, with these
  times in front of him: the code stays 5 digits, without a second step.** If a code leaks, changing it is a later addition.

### 12.3 What parents see
- `GET /v1/parent/child`: the child and their groups, as in `/v1/me` (schedule, rooms, teachers).
- `GET /v1/parent/attendance`: the table the student sees (`/v1/me/attendance`, 8.7); the diary (12.6) is stricter.
- `GET /v1/parent/rating?month=`: the child's month of teachers' ratings and their term grades (29.11, 30).
- `GET /v1/parent/homework-checks`: the child's homework marks of the last 60 days' finished checks (43.3).
- The app's pages: 12.6, 12.7. The calls above stay for older versions.
- The app: the child switcher, the language, add or remove a child. A student can still sign in on a parent's phone (a
  shared phone); signed out, the phone goes back to the parent's screens.

### 12.4 Reports
- `POST /v1/parent/reports {message ≤ 2000, lang: uz|ru, group_id?}` (a class of the child, or general) →
  `parent_reports`, and a Telegram message to the admins' chat (student, class, branch, language, the text, a
  link to the panel). `GET /v1/parent/reports`: this phone's reports with status and answer (another phone of
  the same child doesn't see them).
- Admin panel → **Parents** (`GET /v1/admin/parent-reports?status=open|handled&office_id=`): reports about
  students of the admin's branches, newest first; *Mark handled* with an optional answer the parent sees
  (`POST /v1/admin/parent-reports/{id}/handled {reply ≤ 1000}`).

### 12.5 Parents' numbers (D73)
- The sync reads each student's HolliHop contact persons (`GetStudents`' `Agents`) and keeps only their **numbers**
  and **who they are** (`WhoIs`, free text: "Onasi", "Мама"…), never their names, emails or anything else
  (`parent_contacts`: student, E.164 phone, who_is, position, use_by_system). Each `Mobile` and `Phone` that is a valid **mobile**
  number (libphonenumber, as 5; a fixed line can't take an SMS) is kept once; the others are dropped and counted
  (`parent_phones` in the sync's report). A student the run read is replaced whole; an incremental run's unchanged
  students keep theirs (HolliHop's `lastUpdatedFrom` counts contact changes). HolliHop's `UseMobileBySystem` is
  kept for the mobile (`use_by_system`) and not used yet: messages go to every number. For deciding, the panel's
  HolliHop issues (`parent_numbers` of `GET /v1/admin/data-quality`, by branch) and `makonbook sync`'s summary
  (`allow_system_messages`) count the numbers it allows, doesn't allow and doesn't say of (each number once; a contact
  person's `Phone` has no such mark).
- **Not sent isn't empty.** A student HolliHop sends **without the `Agents` field** (or null) keeps what is stored,
  and their issue stays as it was; the sync's report counts them (`parents_not_sent`). A full run where **no**
  student has the field says so (`parents` in the report, a warning in `makonbook sync`'s summary). A run that would
  drop **more than 20 percent** of the stored numbers (and at least 10), counted together with what the runs of the
  **last 24 hours** dropped (`parent_number_drops`), drops **none** (`parent_phones_kept`), unless run with
  `--allow-mass-change`. Only the deletions are held back: added and changed numbers go in (a student who would be left
  with fewer numbers keeps the old ones beside the new). Either trouble is told to the admins' chat when it starts and
  **every week** while it holds, until a full run is well again (`parent_number_troubles`); a message that failed is
  sent with the next run.
- A number on **more than 5 active students** is a filler, not a parent's: nothing is sent to it, the bot doesn't
  link it, and each of those students is an issue `parent_phone_shared` (the number masked).
- The numbers of a student who is **no longer active** are deleted with the next sync; a returning student gets
  them back from it.
- `parent_contacts_read` says a student's contact persons were read: an active student read with **no valid
  number** is a HolliHop issue `parent_phone_missing` (its detail: no contact person, no number, or numbers that
  aren't valid), listed apart in the panel's HolliHop → Issues ("Parents' numbers to fix", with the shared ones).
- What they are for: the homework alerts' SMS and the parents' Telegram bot (43.4). They are personal data: never
  in the logs, shown in the panel only with their last two digits, never in tests but invented ones.

### 12.6 The pages (built; D80)
`internal/parentpages`: one light call a page, for the phone app's bottom bar. **Codes and facts, no sentences**: the app writes those in Uzbek and Russian.
It decides nothing that is decided elsewhere. Every grade is **0 to 5 with one decimal, null for "nothing yet"**, never 0.
- **A lesson's state** (`homework.ChildLessons`, `lessonState`): `planned`, `waiting` (begun, or just over, and not certain), `present`, `late`, `absent`, `not_recorded`. **Only
  what is known:**
  - the app's attendance by **the alerts' rule** (`decide` in `presence.go`, 43.4) counts, and **for good**: a parent who was told of an absence never reads that the child came, whatever HolliHop
    says later. A mistake is put right in the app's attendance (the teacher within 24 hours, the office any time), not in HolliHop;
  - where the app isn't certain, HolliHop can only say **"absent"**, and only when **a person must have set it**: the app wrote nothing there (no attendance in the app, or writing off), or HolliHop answered `set_manually`. Otherwise it is
    the echo of an attendance nobody took;
  - HolliHop's "not absent" is **never "came"**: a lesson nobody marked has it too (4.5);
  - else `not_recorded`: not an absence, and in no count.
  **The two are never counted together:** "came to 18 of 20" (`summary.lessons`, `came`, `late`, `absent`) is of the lessons certain in the app; HolliHop's absences of the others are `absent_hollihop`. Counted in one figure, a
  child who always came would seem to have missed most lessons. Groups whose attendance nobody takes in the app are listed for the office (HolliHop → Issues, `without_attendance`: the last 28 days).
  A child's lessons are the lesson days they were on the list for (from the day they joined: a renewal is the same stay), and those an attendance or a finished homework check names them in. A group's
  places on the schedule an hour or more apart on one day are two lessons with one attendance: the same state (but `planned` until it begins), the homework on the first, one item in the news.
- **Homework**: `done`, `not_done`, or null (not checked, not decided yet, or told as an absence).
- `GET /v1/parent/home`: today's lessons, the next one (two weeks ahead at most), the unread count, and `news` in the order to show: what needs **attention**
  first (absent, homework not done, a grade or a result below 3.0, an exam missed; late isn't), then the newest; 20 at most. A lesson is one item with its
  homework. Lessons and weekly grades of 7 days, exams whose result came out in 14. Each has `open`, the same links as the notifications' (39.6).
- `GET /v1/parent/grades`: a group a child is in now (also with nothing yet; not one that begins later), then those they left with something in them: the present course's grade
  and its parts with their weights, the weekly grades of 26 weeks (29.12) with the five scores and the comment, every exam (`counts`: false for the lowest monthly test when it is left out), the
  courses before; and the month's rating with the place. **The present course** is, of those that have begun, the last with a grade: a final that is only planned ends nothing, and a finished course's grade
  stays until the next has enough behind it: an exam's result, or 3 of the teachers' grades (`enough`; until then its weeks are in the list of weeks). The course grade is 40.2's percent as 0 to 5: **percent ÷ 20** (`exams.OutOfFive`, the only place), from the percent before it is rounded. An exam missed has
  no figures, though it counts 0 in the course.
- `GET /v1/parent/diary?month=`: one of the last six months, day by day, with a summary ("18 of 20 lessons": those whose attendance is certain; late is
  there; 0 lessons: the app says nothing of it) and the days still to come.

### 12.7 The teachers (built; D80)
- `GET /v1/parent/teachers`: the teachers on the schedule of the groups the child is in **now** (only of the weekdays they go on; a group whose schedule begins later: those it begins with).
  **Never a substitute:** a place on the schedule for less than a week is one. One the office puts in the teacher's place (D12) is told by who taught the last six lessons **of that place's weekdays** (`week_lesson_teachers`, 29.12, which the
  worker writes also before weekly ratings begin, else who took the attendance; `regulars` in `teachers.go`): its own teacher taught at least a third of them, the first a week ago or longer; so one lesson a week is as good as five. Who didn't
  isn't shown yet, and the teacher missing from the place stays meanwhile; a new teacher appears after a week, or at once when the one before has left the school or nobody wrote down who taught.
- **What is seen of a teacher** is decided in one place (`internal/people/cards.go`), for the parents, the teacher's own profile and the office's list. Only working HolliHop teachers:
  - the **photo**: the school's portrait (37.10), never the account's;
  - the **phone**, always, but only a number **nobody else at the school has**: no other teacher, employee or student of today, parent (12.5) or web account, in HolliHop or on the staff list, however it is typed (compared by the
    last nine digits). HolliHop's comes first, then the staff list's (44.1). **Not somebody else:** the teacher's own row on the list, an entry under the same name (in any order, with or without a patronymic), their own web account (first and last name
    both the same), and people who left. **Family:** a current student with the teacher's surname (also as Karimov and Karimova), or that student's parent in HolliHop, doesn't hide it either; it may be the other parent's, so these are listed for the office
    (`family_phones`). In every case the office can say that a number **is the teacher's, or isn't** (`PUT /v1/admin/teachers/{id}/phone-said {phone, theirs}`, `DELETE` takes it back; the `hollihop` right, teachers of the admin's branches), kept with who and when
    (`said_phones`); it is of that number: another one later is another question. Teachers without a number are listed in HolliHop → Issues
    (`teachers_without_phone` of `GET /v1/admin/data-quality`, by branch) with the reason and who else has it (a name only where the admin may see that person);
  - where that gives **no** number, the one the teacher **signs in with**, once they agree (31 Dec 2026): `parent_card.phone_to_show` is it, `PUT /v1/me/parent-phone {phone}` shows it and `{phone: null}` takes it back
    (`409 phone_changed` for any other number). Kept as the number it was (`phone_shown`), so another one to sign in with is asked about anew. It is their own word for a number somebody else has too, so the office still sees who (`family_phones`) and
    its word is stronger: one it said isn't theirs is neither shown nor offered;
  - the **Telegram username** the teacher set and **confirmed**: `PUT /v1/me/telegram-username {username}` saves it (with or without @, or a t.me link; null takes it away), and after opening its page the teacher says it is theirs
    (`POST …/confirm {username}`). Only then parents see it. Another teacher's is refused (`409 telegram_username_taken`). The office sees them on the Employees page (in the record, and all of them below) and can take one
    away (`DELETE /v1/admin/teachers/{id}/telegram-username`, the `staff` right). It has nothing to do with the Telegram sign-in (21.3).
- A teacher sees exactly what parents see: `parent_card {phone, telegram_username, photo_url}` in `GET /v1/me`, and `telegram_to_confirm`, `phone_to_show`, `phone_shown_by_teacher`; null for students and support teachers' accounts (36.6).
- The **support teachers** of these teachers (43.2) come with a name and portrait, **never a number**. Office staff aren't there.
- The **school's phone**: Parents → The school's phone in the panel (`GET|PUT /v1/admin/parent-settings {school_phone}`; reading: the `parents` right; changing: also every branch). Empty: none.
- The answers are `Cache-Control: no-store`; no name or number is in the log.

```
teachers         + phone_said, phone_said_theirs, phone_said_by, phone_said_at, phone_shown, phone_shown_at (00112), telegram_username, telegram_confirmed_at;  UNIQUE lower(telegram_username) while confirmed
parent_settings  (one row) school_phone, updated_by, updated_at, known_only_since, known_only_until, known_only_by
parent_networks  (network: a hash) trusted, first_seen, last_seen
```

## 13. Admin web (React)

Vite + React + TypeScript + TanStack Query + client generated from `api/openapi.yaml`. Lives in `web/admin/` in this repo so it shares the OpenAPI contract, and ships in the API's image: `admin.makonbook.uz` serves the page and passes `/v1/admin/*` to the API, so page and API share one origin (no CORS).

**Access (D18).** Sign-in with the HolliHop login and password; the session is an HttpOnly, SameSite=Strict cookie (`mb_admin`, 12 h) and every change also needs the `X-MakonBook-Admin` header, which another site's page can't add — so the cookie alone is never enough (CSRF). Sign-in is rate-limited per network and per login name. What a person may do is their **role** (13.1, D57); an admin sees and changes only lessons, groups and people of their offices, every other role all of them. The access list is managed in the panel (`/v1/admin/access`, HolliHop staff and teacher search) by whoever has the `access` right, within what their role may give; **the CEO and the IT moderator are managed only on the server** (`makonbook admin find|offices|list|grant|revoke`), and the server command refuses to remove or change the last of them.

Phase 1 pages: login · sync status & run history (approve guarded runs) · **data quality** (blank/invalid/duplicate phones, teachers without phone) · students / teachers / groups (read-only mirror) · reset password · revoke sessions.
Phase 2: attendance by group/date · teacher override report · HolliHop write errors.

**Built (API, phase 2 step 4)** — every endpoint filters by the admin's branches in SQL (`internal/platform/scope`); another branch's row is "not found":
- `GET /v1/admin/lessons?date=&office_id=` — every lesson that day, with teachers and attendance counts. Left out: lessons nobody can take attendance for (no teacher on the schedule in HolliHop, or only fired ones), and lessons with nobody on the list unless the group is **new** (schedule began within 30 days and nobody has attended yet; shown as "No students"). In practice the left-out ones are finished groups whose schedule was never closed in HolliHop. Online lessons (online branch or learning type) aren't in the panel at all; individual lessons show as "Individual".
- `GET /v1/admin/attendance/sessions/{id}` — marks, every change (`history`), and each mark's HolliHop write status. `PUT …/marks/{client_id}` — admin correction (8.4).
- `GET /v1/admin/reports/corrections?from=&to=&teacher_id=` — per teacher: lessons opened, corrections, `made_present` (absent or not scanned → present/late); plus the 500 newest changes.
- `GET /v1/admin/hollihop/writes?status=` — counts by status and failed / set-manually writes; `POST …/{id}/retry` re-queues a failed one. Shows whether writing is on (dry run).
- `GET /v1/admin/data-quality` — the panel's **HolliHop issues** page: groups to fix (`no_teacher`, `no_students`: the lessons left out above, with the last lesson anyone attended and what to do) and people who can't sign in (phone issues of their branches' students and teachers).
- The `access` right: `GET /v1/admin/access` (the list, and the roles the reader may give), `GET /v1/admin/access/history`, `PUT|DELETE /v1/admin/access/{employee|teacher}/{id}` (a role and, for an admin, branches), `GET /v1/admin/staff?q=`.

**Built (web, phase 2 step 5)** — `web/admin`: sign-in; Lessons (a day's lessons by branch, attendance status and counts); a lesson's attendance with per-student correction, how each mark was set, HolliHop status and history; Teacher corrections (per teacher, "made present" first; all changes); HolliHop writes (dry-run notice, counts, failed / set by hand, retry); HolliHop issues (groups to fix, people who can't sign in); Admins (since D57, 13.1: people by role, Give access with a role and, for an admin, branches, Change, Remove, and History; the CEO and the IT moderator are listed but managed on the server). Branch filter on every page for admins with several branches. Served at `ADMIN_HOST` with a strict CSP; the page never sees the session cookie.
Phase 3: content authoring (9.4).

**Redesign (2026-11, the web's design system)**: the panel takes sat.makonbook.uz's tokens, type and building blocks (Nunito, light and dark with a toggle, the floating sidebar panel with grouped sections, cards, pills, segmented tabs, the reference's table style), copied into `web/admin` and kept in step with makonbook-web by hand; the question editor keeps its logic under the new skin. New page **Issue reports** (9.6): open and resolved reports, newest first, with the student, the test and place, kind, reason and text; resolve and reopen; editors open the question in the editor.


### 13.1 Roles and rights (D57)

Each person on the access list has one role. The server keeps the rights of each role (`internal/admin/roles.go`) and guards every admin route by a right (`Handler.Need`, any of the rights named); a page the role can't open answers 403 `forbidden`. `GET /v1/admin/me` gives the role, its rights and whether it sees every branch; the panel lays itself out from that (`web/admin/src/lib/nav.ts`) and shows a page only for its right.

| Right | Opens |
|---|---|
| `school` | The school's statistics (38) |
| `results`, `results_settings` | SAT results (37); its settings, merges, senders, portraits and Match again |
| `activity` | Who uses it (31) |
| `attendance` | Lessons, a lesson's marks, teacher corrections |
| `hollihop` | HolliHop writes and issues |
| `merge_accounts` | Merging a web account into the HolliHop person with its number |
| `rating` | Missed ratings, lesson calendars, the rating's rules (29) |
| `exams` | Mid-term and final exams and term grades (30, 35) |
| `support`, `support_lessons`, `support_topics` | Support teachers, lessons and topics (36) |
| `parents` | Parents (12) |
| `practice` | Practice tests, the question editor, competitions, tests kept for exams |
| `reports` | Students' issue reports (9.6) |
| `arena` | The Arena's moderation (32, 33) |
| `courses` | The courses' flows and delays (42.6) |
| `course_reviews` | Reviewing and undoing large lesson changes (42.6) |
| `staff` | The employees, their photos and who they are in HolliHop (44) |
| `homework` | Groups without homework, the reminder to teachers (46.10) |
| `homework_costs` | The limits of homework from PDFs, and what reading them uses (46.10) |
| `access` | The access list and its history |

| Role | Rights | Branches | Panel |
|---|---|---|---|
| CEO | all | all | Opens on the school overview; Employees, SAT results, Who uses it and Admins in the sidebar; the rest under More |
| IT moderator | all | all | Everything in the sidebar |
| Manager | all but `exams`, `arena` and `homework_costs` | all | Figures, Employees, attendance, HolliHop, the rating, support, Courses and Admins; parents, practice, competitions and reports under More |
| Admin | `attendance`, `hollihop`, `support`, `support_lessons`, `parents`, `courses`, `homework` | their own | Attendance, HolliHop, Support, Parents, Courses (Delays), Homework |
| Methodist | `practice`, `reports`, `support`, `support_topics`, `course_reviews` | all | Practice tests, competitions, reports, support teachers and topics, Courses (Reviews) |
| Examiner | `exams` | all | No sidebar: a top bar with To do, Exams, Re-checks and Term grades |

The sidebar lists **areas**; an area's other pages are **tabs** over the page (Attendance: Lessons, Teacher corrections; HolliHop: Writes, Issues; Rating: Missed ratings, Weekly ratings, Lesson calendars, Rules; Exams: Exams, Term grades; Support: Teachers, Lessons, Topics; Practice tests: Tests, Questions to fix; SAT results: Statistics, Certificates, Settings). **More** folds the areas a role uses rarely; it stays open once opened (per browser) and opens by itself on a page under it.

**Who gives what.** The CEO and the IT moderator give, change and remove managers, admins, methodists and examiners; a manager gives admins, methodists and examiners. The panel never makes or changes a CEO or an IT moderator (`role_protected`), nor anyone's own access (`own_access`); a fired person can't be given access (`fired`). An admin needs at least one branch; no other role has branches. Every change is kept in `admin_access_changes` (when, who, the role and branches before and after, by whom, or "on the server") and shown under Admins → History.

The person's sessions end at once when they are removed; a changed role takes effect on their next request.


### 13.2 SATMAKON accounts (D58)

For people HolliHop doesn't list (an examiner from outside, the CEO's assistant). An account is `admin_accounts`: a
**username** (3 to 30: latin letters, digits, `_` or `.`, starting with a letter; kept in lower case), a **name**,
and an argon2id **password**, NULL until set. Its access is an ordinary `admin_access` row of member type `Account`,
given, changed and removed like anyone's (13.1), and in the history; **removing it deletes the account**, so the
username is free again.

- **Making one:** Admins → Give access → New SATMAKON account (name, username, role, an admin's branches):
  `POST /v1/admin/accounts`, with the limits of the reader's role (`role_protected`; `username_taken`,
  `invalid_username`). A CEO or an IT moderator account only on the server: `makonbook admin account create
  <username> "<name>" --role ceo`.
- **The setup link:** the answer is a one-time token, shown once, that the panel makes into `<panel>/setup#<token>`
  (after `#`, so it never reaches a server log). Only its sha256 is kept. It works for **48 hours** and **once**: the
  page asks `POST /v1/admin/setup/check` whom it is for, then `POST /v1/admin/setup` sets the password (10 to 128
  characters, not containing the username: `weak_password`); a used or expired link answers 410
  `setup_link_invalid`. Setting the password ends every session of the account.
- **A forgotten password:** a new link (the row's New link, `POST /v1/admin/accounts/{id}/setup`, or `makonbook admin
  account link <username>`), from whoever may change that person's role; the old password works until the new link is
  used. Nobody makes their own link.
- **Signing in:** the sign-in page has two ways, HolliHop login and SATMAKON account (`kind: satmakon`), the last one
  used remembered in the browser. A SATMAKON account is checked by us alone: HolliHop isn't asked, and nothing about
  being fired applies. The limits are the sign-in's (20 a network, 5 a name and kind, in 15 minutes); a wrong
  username or password costs the same time either way.

### 13.3 Languages (D71)

The panel speaks **English, Russian and Uzbek** (Latin script). It opens in the browser's language (the first of
Russian, Uzbek or English the browser prefers; English when none), and **EN, RU, UZ** in the sidebar's foot (in the top
bar on a phone and for examiners, and on the sign-in and setup pages) changes it, kept in this browser
(`mb.admin.lang`); nothing about it is stored on the server. Switching draws the page again in the new language and
keeps its data.

- **Everything the panel writes** is translated: titles, tabs, buttons, labels, notes, empty states, tooltips, its own
  error wording, and dates (months and weekdays in each language, the school's time zone) and numbers (1,234.5 in
  English; 1 234,5 in Russian and Uzbek).
- **What the API writes stays in English for now**: its error messages, a credit's reasons (`why_not`, `match_why`,
  `no_points`), Match again's results, Claude's reasons. Names from HolliHop and test content are never translated.
- How it is built: the code writes English, which is the key into a Russian and an Uzbek dictionary per area
  (`web/admin/src/i18n`, with the glossary); `npm run lint` refuses a phrase without both translations and text put on
  the page without going through them.

## 14. Backend architecture (Go)

### 14.1 Layout — modular monolith, packaged by feature
```
cmd/makonbook/main.go        subcommands: serve | worker | migrate | admin-create
internal/
  platform/                  config, postgres pool, http server, logging, clock, ids
  hollihop/                  API client + DTOs, behind an interface (fake in tests)
  sync/                      jobs, guard, run log, cursor
  people/                    students, teachers, groups, schedules, enrollments, rosters
  auth/                      login, sessions, password, lockout
  attendance/                lesson days, sessions, tokens, scans, overrides, outbox
  practice/                  questions, tests, publishing, attempts
  vocab/                     (phase 4)
  admin/                     admin users, admin-only handlers
db/
  migrations/                goose SQL migrations
  queries/                   sqlc query files
api/openapi.yaml             contract for mobile + admin web
web/admin/                   React admin app
```
Inside a feature: `handler.go` (HTTP ↔ service), `service.go` (rules), `store.go` (sqlc). Features depend on each other only through small interfaces; no cross-feature table access.

### 14.2 Libraries
`net/http` (Go 1.22+ routing) · `pgx/v5` · `sqlc` · `goose` · `log/slog` · `oapi-codegen` (server types) · `golang.org/x/crypto/argon2` · database tests run against a real Postgres, each in its own throwaway database (`internal/platform/testdb`); CI uses a Postgres service container.

### 14.3 Conventions
- OpenAPI is the source of truth; mobile uses `openapi-typescript` + `openapi-fetch`.
- Errors: JSON `{ "error": { "code", "message" } }`, stable codes.
- All times stored UTC; office timezone kept for lesson-day logic (HolliHop `OfficeTimeZone`).
- No secrets in repo; `.env.example` documents variables.
- CI: `go vet`, `golangci-lint`, tests with Postgres, OpenAPI lint, admin web typecheck/lint/build.

## 15. Data model (phase 1–2)

The authoritative schema is `db/migrations/`; this is the overview.

```
-- built (phase 1, step 2)
offices(id PK, name, utc_offset)
groups(id PK, name, discipline, level, learning_type, office_id FK, removed_at)
schedule_items(id PK, group_id FK, begin_date NULL, end_date NULL, begin_time, end_time,
               weekdays smallint, classroom, teacher_ids int[])
teachers(id PK, first_name, last_name, phone_raw, login_phone UNIQUE NULL, fired,
         deactivated_at)
students(client_id PK, hh_student_id, first_name, last_name, phone_raw,
         login_phone UNIQUE NULL, hh_status_id NULL, office_ids int[], deactivated_at)
enrollments(id PK, group_id FK, student_client_id FK, begin_date NULL, end_date NULL, weekdays)
data_quality_issues(id, person_kind, person_id, kind, detail, first_seen_at, last_seen_at,
                    resolved_at)                -- one open row per (person, kind)
sync_runs(id, mode, status, started_at, finished_at, stats jsonb, error)
sync_cursors(name PK, value)

-- built (phase 1, step 3)
students.activated_at, teachers.activated_at       -- start of the current active period
credentials(person_kind, person_id PK, username UNIQUE NULL, password_hash NULL,
            password_changed_at NULL, failed_attempts, locked_until NULL)
            -- no row / stale password = default password
auth_sessions(id, token_hash UNIQUE, person_kind, person_id, device_id, created_at,
              last_seen_at, expires_at, revoked_at)

-- built (phase 2, step 1)
lesson_days(group_id FK, date, minutes, schedule_item_ids int[], PRIMARY KEY(group_id, date))
            -- HolliHop's actual lesson dates (GetEdUnits?queryDays), today −7 … +14 days,
            -- refreshed by every sync run; an empty answer keeps the stored days

-- built (phase 2, step 2)
attendance_sessions(id uuid PK, group_id FK, date, teacher_id FK, secret bytea, starts_at, ends_at,
                    opened_at, finished_at NULL, finished_by (teacher|auto), UNIQUE(group_id, date))
attendance_marks(session_id FK, student_client_id FK, state (pending|present|late|absent),
                 source (scan|teacher|auto) NULL, scanned_at NULL, device_id NULL, updated_at,
                 PRIMARY KEY(...), UNIQUE(session_id, device_id))   -- one row per roster student
attendance_audit(id, session_id, student_client_id, actor_kind (student|teacher|system), actor_id NULL,
                 from_state, to_state, at)                         -- every change

-- planned
admin_users(id, email UNIQUE, password_hash, totp_secret, role, created_at)

attendance_records(group_id, student_client_id FK, date, pass bool,
                   PRIMARY KEY(student_client_id, group_id, date))   -- HolliHop's marks, read-only (built)
hollihop_outbox(id, session_id FK, group_id, student_client_id, date, pass,
                status (pending|sent|unchanged|set_manually|dry_run|superseded|failed),
                attempts, next_attempt_at, last_error, created_at, done_at)   -- built, step 3

-- built (phase 3, step 3): admin_access.editor (practice editors, D21)
-- built (phase 3, step 1): see 9.2
questions(id uuid PK, subject, type, content_hash UNIQUE, passage, stem, choices jsonb, figures jsonb,
          correct, accepted text[], explanation, domain, skill, difficulty, status, ai_risk, version, …)
question_versions(question_id FK, version, content jsonb, source (import|editor), created_by, created_at)
practice_tests(id uuid PK, code UNIQUE, title, created_at)
practice_test_questions(test_id FK, subject, module, position, question_id FK, PRIMARY KEY(test_id, subject, module, position))
question_ai_reviews(id, question_id FK, test_id FK, qid, csv_id, risk, verdict, record jsonb, UNIQUE(test_id, qid))
-- built (phase 3, step 5): see 9.5
practice_test_versions(test_id FK, version, content_hash, package jsonb, bytes, published_at, PRIMARY KEY(test_id, version))
practice_published_images(file PK, content_type, bytes, width, height)
practice_attempts(id uuid PK (the device's), student_client_id FK, (test_id, test_version) FK, sections text[],
                  started_at, finished_at, answers jsonb, scores jsonb, received_at)
-- built: see 9.6
parked_questions(id uuid PK (the device's), student_client_id FK, test, version, subject, module, position,
                 question_id, folder, reason NULL, note, fix, status (waiting|sorted), created_at, updated_at)
practice_reports(id uuid PK (the device's), student_client_id FK, test, version, subject, module, position,
                 question_id, kind (question|technical), reason NULL, text, status (open|resolved), created_at,
                 resolved_at, resolved_by)
student_goals(student_client_id PK FK, target_math NULL, target_rw NULL, exam_date NULL, updated_at)
-- built (accounts): see 21
students.source ('hollihop' | 'self'), students/teachers.first_name_custom, last_name_custom NULL
            -- self-registered students' ids: sequence self_student_ids, -1000001 and down;
            -- every FK to students is ON UPDATE CASCADE (enrolment re-keys)
practice_tests.open_to_all                           -- DAY1–DAY10: registered students take them
phone_codes(id, phone, purpose (signup|reset), salt, code_hash NULL, ip, tries, created_at, expires_at, used_at)
email_codes(id, email, salt, code_hash, ip, tries, created_at, expires_at, used_at)
credentials.email UNIQUE NULL                        -- lower case; sign-in identifier
auth_tickets.identity (a phone ticket's identity ticket hash), revealed_phone (an identity's one shown phone)
telegram_links(telegram_id PK, person_kind, person_id, username, created_at, UNIQUE(person_kind, person_id))
telegram_phone_checks(…)                             -- unused since D31
photos(id PK, content_type, data, created_at); credentials.photo_id
credentials.photo_chosen                             -- the person set or removed their photo (D32)
oauth_states(state_hash PK, purpose (signin|verify), verifier, person_kind, person_id, return_path, created_at,
             expires_at, used_at)                    -- Telegram's OpenID Connect flow
google_links: several per person (D31)
auth_tickets(token_hash PK, purpose (signup|reset|google|google_signup), phone NULL, google_sub NULL, email,
             first_name, last_name, created_at, expires_at, used_at)
google_links(sub PK, person_kind, person_id, email, created_at, UNIQUE(person_kind, person_id))
-- built (phase 4): see 11
vocab_lists(id uuid PK, slug UNIQUE, title, position, removed_at)
vocab_words(id uuid PK, list_id FK, position, word, part_of_speech, definition, example, image, removed_at,
            UNIQUE(list_id, lower(word)))
vocab_images(file PK, content_type, bytes, width, height)
vocab_deck(version, built_at)                          -- one row
vocab_reviews(seq PK, id uuid UNIQUE (the phone's), student_client_id FK, word_id FK, rating, reviewed_at,
              duration_ms, state, due, stability, difficulty, scheduled_days, received_at)
```

## 16. Hosting & data
- The existing MakonBook VPS (Hetzner, DE; 2 vCPU, 3.7 GB RAM), shared with the Django site, the leaderboard, sat-makon.uz and school28. Guide: `deploy/DEPLOY.md`.
- **Edge:** the existing `makonbook-nginx` container owns :80/:443 and terminates TLS; `api.makonbook.uz` gets its own server block and its own Let's Encrypt lineage (the shared SAN cert is not touched). The API trusts `X-Forwarded-For` from it (`TRUST_PROXY=true`).
- **Containers:** `makonbook-api` (serve) and `makonbook-api-worker` (sync) from `nazacd/makonbook-api`, built by GitHub Actions and pulled from Docker Hub like the other services; on the shared `sat_makon_network`, no published ports, read-only filesystem.
- **Database:** the shared `db` container (Postgres 16, own Compose project `/opt/sat-makon/postgres`). MakonBook has its own database `makonbook_api` and a **non-superuser** role `makonbook_api`; no access to the other apps' databases. Dev and CI use Postgres 16 to match.
- **Security:** the server audit (2026-10) found Postgres published to the internet with a weak superuser password under active brute force. Fixed: Postgres moved to its own Compose project bound to 127.0.0.1, superuser password rotated, no signs of intrusion. Still recommended: Hetzner Cloud Firewall (inbound 22/80/443).
- **Backups:** nightly `pg_dump` of every database in `db` (there were none before), 14-day retention on the server; copy off-site (Hetzner Storage Box) and **test a restore** once a month.
- Data minimisation: only fields listed above; no birthdays. Parents use the app anonymously (a code and a device id);
  since D73 the parents' **numbers** and "who is" are copied from HolliHop for the homework alerts (12.5), and a
  parent who links the Telegram bot gives it their number (43.4): never their names, emails or birthdays.
- **Legal note:** Uzbekistan's personal-data law requires citizens' personal data to be stored in Uzbekistan. Hosting in Germany was chosen knowingly (HolliHop itself is hosted abroad too). Revisit if the business needs to be compliant.

## 17. API outline (v1)

```
GET  /v1/app/config                   {min_app_version, …} — no auth; app blocks itself if older
POST /v1/auth/login                    {login, password} → {token, must_change_password, role}
POST /v1/auth/change-password
POST /v1/auth/logout
GET  /v1/me                            profile, role, groups
PUT  /v1/me/profile                    {first_name, last_name} — own names (21)

# accounts (21)
POST /v1/auth/email/start              {email} → {resend_in, expires_in}; a code by email
POST /v1/auth/email/verify             {email, code} → {status: signed_in, token, expires_at, user} | {status: new, email_ticket}
POST /v1/auth/signup                   {email_ticket, first_name, last_name, password} → login (no phone yet)
GET  /v1/auth/google/start?return=     302 to Google (PKCE, state cookie)
GET  /v1/auth/google/callback          302 to WEB_ORIGIN/auth/google#ticket=…&return=… or #error=…
POST /v1/auth/google/ticket            {ticket} → login (linked, by email, or a new account)
POST /v1/auth/telegram/start           {purpose: signin|verify, return?} → {url} (verify: bearer)
GET  /v1/auth/telegram/callback        302 to WEB_ORIGIN/auth/telegram?ticket=…&purpose=…&return=… or ?error=…
POST /v1/auth/telegram/ticket          {ticket} → login (linked, by phone, or a new account)
POST /v1/me/phone/start                {phone} → {resend_in} (no phone yet)
POST /v1/me/phone/verify               {phone, code} → login (the phone set, or merged into its owner)
POST /v1/me/phone/telegram             {ticket (verify)} → login (as /v1/me/phone/verify)
POST /v1/me/email/start                {email} → {resend_in, expires_in} (21.10)
POST /v1/me/email/verify               {email, code} → the profile, with the new email
PUT  /v1/me/parent-phone               {phone | null} → the profile (teachers: parents see the number they sign in with, 12.7)
POST /v1/auth/phone/start              {phone, purpose: reset} → {resend_in, expires_in}; SMS code
POST /v1/auth/phone/verify             {phone, code, purpose: reset} → {ticket}
POST /v1/auth/reset                    {ticket, password} → login
GET  /v1/photos/{id}                   a profile photo (no token, long cache)
PUT|DELETE /v1/me/photo                own photo (raw JPEG/PNG/WebP ≤ 512 KB) → profile
PUT  /v1/me/telegram-username          {username} → profile (12.7, teachers); POST …/confirm
PUT  /v1/me/ai-permission              {allowed} → profile (45.1)
PUT  /v1/me/chat-rules                 {version} → profile (45.3)

# teacher
GET  /v1/teacher/lessons?date=         lesson days for the teacher
POST /v1/attendance/sessions           {group_id, date} → {session_id, secret, roster}
GET  /v1/attendance/sessions/{id}      live marks
POST /v1/attendance/sessions/{id}/finish
PUT  /v1/attendance/sessions/{id}/marks/{client_id}   override

# student
POST /v1/attendance/scan               {session_id, window, sig, device_id}
GET  /v1/me/attendance                 own attendance table (8.7)

# practice (phase 3)
GET  /v1/practice/tests                catalog: open (published version) or locked (progress)
GET  /v1/practice/tests/{code}/package package of a version + signed image links (6 h)
GET  /v1/practice/tests/{code}/stats   per question of the latest version: answered, correct (9.6)
POST /v1/practice/attempts             idempotent by client UUID; graded on the server
GET  /v1/me/practice/attempts          the student's attempts
GET  /v1/teacher/groups/{id}/practice  a group's students and their attempts
GET  /v1/me/parked                     the student's parked questions ("Ask later", 9.6)
PUT|DELETE /v1/me/parked/{id}          park or change one (idempotent by client UUID); remove one
GET  /v1/teacher/groups/{id}/parked    a group's students' parked questions
POST /v1/practice/reports              "Report an issue" on a question; idempotent by client UUID
POST /v1/me/assessments/{id}/reports   the same from a set of bank questions (9.6)
GET|PUT /v1/me/goals                   the student's SAT targets and exam date (9.6)

# roadmaps (22)
GET|POST /v1/me/onboarding             a registered student's answers; POST sets goals and roadmaps
GET  /v1/me/roadmaps                   the student's roadmaps; GET …/{id} with units and lessons
GET  /v1/me/roadmaps/{id}/lessons/{lessonId}              a lesson, its level check and homework
POST /v1/me/roadmaps/{id}/lessons/{lessonId}/assessments  start or continue one
GET  /v1/me/assessments/{id}           PUT …/answers saves; POST …/submit grades
GET  /v1/logos/{slug}                  a stop's university logo (no sign-in)

# assignments and notifications (23)
GET  /v1/me/assignments                the student's homework, level checks and exams, with their standing
POST /v1/me/assignments/{id}/start     an assigned homework or level check: the open assessment, or a new one
GET  /v1/me/notifications              newest first, with the unread count; PUT …/read {ids} | {all}
GET|POST /v1/teacher/assignments       a teacher's groups' assignments (?group_id=); give one (any teacher of the group)
POST /v1/teacher/assignments/draw      questions for a set, not saved: the preview, and a set after a swap
GET|PUT|DELETE /v1/teacher/assignments/{id}   with its questions; change or close; delete while nobody started
GET  /v1/teacher/assignments/{id}/results     per student and per question; …/{client_id}: one student's work
GET  /v1/teacher/questions?subject=&skill=&difficulty=&q=   approved questions to swap in (previews)
GET  /v1/teacher/taxonomy              domains and skills with approved counts per difficulty
GET  /v1/teacher/curriculum            the imported courses, lessons and their level check and homework specs
GET  /v1/teacher/groups/{id}/roadmap   a group's course(s) and every student's progress

# vocabulary (phase 4)
GET  /v1/vocab/deck?have=              every list and word (or "unchanged")
GET  /v1/vocab/lists/{slug}/images     signed image links (6 h)
POST /v1/vocab/reviews                 the phone's review log, 200 at a time, idempotent by id
GET  /v1/me/vocab/reviews?after=       the student's reviews, to rebuild a phone
GET  /v1/teacher/groups/{id}/vocab     a group's progress

# admin (cookie session, D18)
POST /v1/admin/login                   {login, password} → HolliHop checks; access list; sets mb_admin
POST /v1/admin/logout
GET  /v1/admin/me                      name, super, branches they can see
GET  /v1/admin/lessons?date=           lessons of their branches, with attendance counts
GET  /v1/admin/attendance/sessions/{id}            marks, history, HolliHop write status
PUT  /v1/admin/attendance/sessions/{id}/marks/{client_id}   admin correction, any time
GET  /v1/admin/reports/corrections     teachers' corrections
GET  /v1/admin/hollihop/writes         write-back status; POST …/{id}/retry
GET  /v1/admin/data-quality            phone issues
GET|PUT|DELETE /v1/admin/access…       access list (the access right, 13.1); GET /v1/admin/staff?q=
GET  /v1/admin/practice/reports?status=   students' issue reports (9.6); PUT …/{id} {status} resolves or reopens
/v1/admin/...                          later: sync runs, people, reset, content
```

## 18. Mobile app changes

- Routes: `(public)` — welcome, placement, login; `(student)`; `(teacher)`. Root layout picks by auth state/role. Placement offered on first launch and always reachable from the welcome screen.
- New deps (check Expo SDK 57 docs before adding, per `AGENTS.md`): `expo-secure-store`, `expo-camera` (QR scanning), `react-native-qrcode-svg` (teacher QR, uses existing `react-native-svg`), `@tanstack/react-query`, `openapi-fetch`, `expo-file-system`, `expo-image`.
- **Practice tests** (built: phase 3, step 6; the mobile repo's AGENTS.md): a Practice tab — students download a
  published version (package + images, stored on the phone) and take it offline: the full test or one section,
  modules in order with Bluebook timing (32/35 min), mark for review, strike out choices, the Desmos calculator in
  Math; progress is saved as they go and the clock stops while they're away. Finished attempts are graded on the
  phone with the package's keys and scales (the same rules as the server), kept per person, and uploaded when
  online; results show the estimated scores and every question with its explanation. Teachers get the Practice tab
  with their groups and each student's attempts. The runner reuses the placement test's components (choices,
  grid-in, timer, navigator, calculator) rather than one shared engine; the placement flow is unchanged.
- Development builds via EAS (`development` profile exists). iOS via EAS Build + TestFlight (Apple Developer account required).
- Agent feedback loop: run Claude Code **locally** on the computer the Android phone is plugged into; the agent installs/launches the dev build and takes screenshots via `adb`.

## 19. Phases

**Phase 0 — prerequisites (non-code)**
- Admins fill in the 39 missing teacher phones and fix student phone issues (4 blank, 5 invalid, 4 duplicates).
- Apple Developer account; domain + DNS for API and admin.
- Confirm `SetStudentPasses` behaviour on one real lesson (8.6).

**Phase 1 — foundation**
Go skeleton, DB, migrations, sync worker with guards, auth, OpenAPI; admin web (sync, data quality, people, reset); mobile: force-update check, login, forced password change, role shells, profile; placement data changes (section 10). Deploy to Hetzner.

**Phase 2 — attendance**
Lesson days, sessions, QR, scanning, overrides, outbox write-back (dry-run until the test lesson), student attendance table, admin attendance pages.

**Phase 3 — practice tests**
1. Question bank + importer of AI-reviewed tests (built). 2. AI review of all 60 tests (running). 3. Editor panel
(built). Auto-approval of green questions, editors' Approve, the fix step (built). 4. The Telegram group vote
(Bluebook-style images, Approve/Deny) (built). 5. Unlocking tests: publishing, catalog, download, attempts
(built). 6. Mobile: the Practice tab, offline test runner, results and review, teachers' group view (built).

**Phase 4 — vocabulary** (built: import, deck, FSRS on the phone, review log sync, teachers' view). **Phase 5 — parents** (built: codes, read-only child view in Uzbek/Russian, reports to the panel and Telegram). **Accounts** (built, for the web app: sign-up and password reset by SMS code, Google sign-in, own names, registered students linked at enrolment; section 21). Later: Telegram login/reset, push notifications.

## 20. Open items
- **Merging** a HolliHop person already stored with a self-registered account that has their phone
  (`self_account_conflict`, D23): built as a button on HolliHop issues, for the `merge_accounts` right (13.1),
  (`POST /v1/admin/data-quality/issues/{id}/merge`): the web account is merged into the person as when a
  number is proved (21.4), and the number signs them in at once.
- **Registered students in the phone app** (D27): allowed for now; decide whether the app should offer them
  anything, or send them to the web.

Deferred on purpose: stricter device policy (D14), substitute-teacher handling without a HolliHop change (D12), Telegram.

## 21. Accounts (built; reworked by D31)

Sign-up is open to everyone, for **student accounts only** (D22); teachers come only from HolliHop, and support
teachers from HolliHop or from the office's panel (36.6). Phone + password login (section 7) is unchanged, and also takes a username or an email. Built
in `internal/auth` (codes, tickets, email, Google, Telegram, adding a phone and merging, photos, own names),
`internal/people` (registered students, the enrolment link, the merge's rows), `internal/platform/sms` (the SMS
gateway) and `internal/platform/mail` (SMTP).

**Ways in (D31):** an email code (`/v1/auth/email/*` → signed in, or `new` → `/v1/auth/signup`), Google
(`/v1/auth/google/*`) or Telegram (`/v1/auth/telegram/*`). Google and Telegram always answer a session: the
linked account, else a match (Google by verified email, Telegram by the shared phone), else a new registered
student. A phone is added afterwards (21.4) unless Telegram shared it.

### 21.1 Who is who
- **Registered** student (`Profile.status = "registered"`): signed up themselves; a row in `students` with
  `source = 'self'`, an id from the sequence `self_student_ids` (−1000001 and down, clear of HolliHop's
  positive ClientIds and of the demo's −1 … −999999), `phone_raw` = `login_phone` = the verified E.164 phone
  (or NULL until they add one), `hh_student_id` = the same negative id, no branch, no HolliHop status. Always
  active; no groups.
- **No phone yet** (`Profile.phone = null`): the content answers **`403 phone_required`** — practice catalog,
  packages, attempts, statistics, Ask later, reports, goals, the vocabulary deck and reviews
  (`auth.RequireContent`). `/v1/me`, profile, password, username, logout, adding a phone and the app config
  work. Enrolled people are never locked (a HolliHop person whose phone is unusable still has the app).
- **A support teacher the office added** (36.6): a row in `teachers` with `source = 'office'` and an id from the
  sequence `office_teacher_ids` (−1000001 and down). `Profile.kind` is `teacher`, `status` `enrolled`, `groups` empty,
  `support` true, `arena` false. Everything of this section is theirs as any teacher's (the first password, SMS and
  email codes, Google, Telegram, Apple; a web account without a phone that proves their number is merged into them).
  When HolliHop has their card the id becomes the card's under the same session.
- **Enrolled**: everyone in HolliHop, teachers too. A registered student becomes enrolled at the first sync
  that stores them from HolliHop with the same verified phone (D23, 6.2): same account, same password,
  username, Google and Telegram links, sessions, attempts, vocabulary, Ask later, reports and goals.
- Practice for registered students with a phone (D26): `practice_tests.open_to_all` (DAY1–DAY10). The
  catalog shows the others locked with `enrolled_only: true`; their package and attempts answer `403
  enrolled_only`. Enrolled students and teachers: no change.
- They may sign in to the phone app (D27).

### 21.2 Codes by email and SMS
- **Rules** (both): 6 digits from `crypto/rand`, stored as SHA-256 with a random salt, good for **10 minutes
  and 5 tries**; only the latest code for an address or phone (and purpose) counts; per address or phone
  **one a minute and 5 a day**, per network **20 an hour** (`429 rate_limited`, `Retry-After`). Wrong: `422
  invalid_code` (tries left in the message); the 5th wrong one spends the code (`429 too_many_tries`);
  expired, used, replaced or never sent: `410 code_expired`.
- `POST /v1/auth/email/start {email}` → `{resend_in: 60, expires_in: 600}` (trimmed, lower-cased, a plain
  `name@domain.tld`, else `422 invalid_email`; SMTP: `SMTP_HOST` (`log` in development), `SMTP_PORT` 587/465,
  `SMTP_USERNAME`, `SMTP_PASSWORD`, `MAIL_FROM`; off: `503 email_unavailable`).
- `POST /v1/auth/email/verify {email, code}` → `{status: "signed_in", token, expires_at, user}` when someone
  active has the address (also the way back from a forgotten password), else `{status: "new", email_ticket}`
  (single-use, 30 minutes). The email is kept in `credentials.email` (unique, lower case).
- `POST /v1/auth/signup {email_ticket, first_name, last_name, password}` → a login: a registered student with
  the email, names (1–60 characters, `422 invalid_profile`) and password (section 7, `422 weak_password`), no
  phone. `409 email_taken` if someone took the address meanwhile.
- SMS (PlayMobile, the old MakonBook's gateway, with its `PLAYMOBILE_*` settings and approved template or text; or
  Eskiz.uz, `ESKIZ_*`; `SMS_PROVIDER`, `SMS_TEXT` with `{code}`, by default `SATMAKON: Your verification code for SATMAKON is {code}`, the old app's text under the new name): Uzbek numbers only (`422
  invalid_phone`). **Reset**: `POST /v1/auth/phone/start {phone, purpose: "reset"}` answers the same whether or
  not anyone signs in with the number (the code goes only to a number that has an account, in the
  background); `POST /v1/auth/phone/verify {phone, code, purpose: "reset"}` → `{ticket}` (15 minutes);
  `POST /v1/auth/reset {ticket, password}` sets the password, unlocks, ends other sessions and signs in (`404
  no_account` if nobody has the number any more). `purpose: "signup"` is gone (`400`).

### 21.3 Google and Telegram
- **Google** (OAuth code flow with PKCE, run by the API; `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET`,
  `WEB_ORIGIN`): `GET /v1/auth/google/start?return=` (state in a signed HttpOnly cookie) → Google →
  `GET /v1/auth/google/callback` (claims: issuer, audience, expiry, a verified email; the token comes straight
  from Google over TLS) → `${WEB_ORIGIN}/auth/google#ticket=…&return=…` (10 minutes) or `#error=google_denied |
  google_failed` → `POST /v1/auth/google/ticket {ticket}` → a login: the linked account; else whoever active has
  the email, with Google linked; else a new registered student with no phone (names, the email, the photo,
  Google linked). Several Google accounts per person (`google_links`).
- **Telegram** (OpenID Connect, https://core.telegram.org/bots/telegram-login; `TELEGRAM_CLIENT_ID`,
  `TELEGRAM_CLIENT_SECRET` from @BotFather → the bot → Login Widget, `WEB_ORIGIN`):
  - `POST /v1/auth/telegram/start {purpose: "signin"|"verify", return?}` → `{url}` at oauth.telegram.org
    (scope `openid profile phone`, PKCE S256). `verify` needs the bearer of a person without a phone (`409
    phone_already_set`). State, verifier, return path and (verify) the person are kept server-side
    (`oauth_states`, by the state's SHA-256, 10 minutes, single use).
  - `GET /v1/auth/telegram/callback`: trades the code at `oauth.telegram.org/token` (Basic auth with the
    client id and secret, the verifier), checks the ID token's signature with Telegram's JWKS (RS256 or ES256),
    issuer `https://oauth.telegram.org`, audience (the client id), expiry; reads `id` (the Telegram user id),
    names, `preferred_username`, `picture` and `phone_number` (digits → E.164, any country; absent when the
    person declined). The claims go under a single-use 5-minute ticket; 302 to
    `${WEB_ORIGIN}/auth/telegram?ticket=…&purpose=…&return=…`, or `?error=telegram_denied | telegram_failed`.
  - `POST /v1/auth/telegram/ticket {ticket}` (signin) → a login: (a) the linked account (and the shared phone
    becomes theirs if they have none and nobody else has it); (b) else whoever active has the shared phone
    (registered or enrolled, student or teacher), Telegram linked if they have none; (c) else a new registered
    student (names, the phone if shared, the photo, Telegram linked). `must_change_password` as at any login.
  - `POST /v1/me/phone/telegram {ticket}` (verify, the same person's) applies the shared phone (21.4); no phone
    shared: `422 telegram_no_phone`.
  - Links (`telegram_links`, one each way) are never taken from someone else active or replace another.

### 21.4 Adding a phone, and merging
- `POST /v1/me/phone/start {phone}` → `{resend_in}`; `POST /v1/me/phone/verify {phone, code}` → a login; or
  Telegram (21.3). Only a registered student without a phone; anyone else: `409 phone_already_set`.
- **Applying phone P for person U** (with Telegram account T for the Telegram way), in one transaction:
  - nobody else active has P → it becomes U's; T is linked to U if free and U has none;
  - an active person O ≠ U has P (registered or enrolled, student or teacher) → **U is merged into O**: U's
    Google accounts move to O; U's email replaces O's; U's Telegram link moves if O has none (else goes); T is
    linked to O if free and O has none; U's photo goes to O if O has none; U's attempts, reviews, parked
    questions, reports and (if O has none) goals move to O when O is a student (deleted when a teacher); U's
    credentials and sessions end and U is deleted. The answer is a login for O (`must_change_password` as at
    any login: an enrolled O still on the default password must replace it).
  - No "Is this you?" and no "already exists" (D31): proving the number is proof enough.
- **Passwords**: `POST /v1/auth/password` takes an empty or missing `current_password` when `has_password` is
  false (Google, Telegram, or never set), so passwordless people set one in Profile.

### 21.5 Photos (D32)
- **Their own**: `PUT /v1/me/photo` with the raw image as the body (everyone signed in: students and teachers,
  with or without a phone, even on the default password). JPEG, PNG or WebP by its bytes
  (`http.DetectContentType`, not the header), decoding (`image.DecodeConfig`, at most 4096 px a side; not
  necessarily square), at most 512 KB (`413 photo_too_large`; otherwise `422 invalid_photo`); 20 an hour per
  person (`429 rate_limited`). It is stored under a new random id and the previous photo row is deleted (old
  URLs are cached as immutable). `DELETE /v1/me/photo` removes it. Both answer the profile and set
  `credentials.photo_chosen`.
- **Copied**: on Google or Telegram sign-in or creation, and when Telegram verifies a phone (for whoever then
  has it, the owner after a merge), a person without a photo who never chose one (`photo_chosen` false) gets a
  copy of the picture (https, at most 512 KB, JPEG/PNG/WebP by its bytes; skipped and logged on any failure). The
  copy is made before the answer is built, so the answer's profile has it. In a merge, U's photo goes to O when
  O has none and never removed theirs (an uploaded photo stays chosen); otherwise it is deleted.
- Kept in `photos` (the database; R2 would still need the API to serve it, as pages load images from their own
  origin only) and served at `GET /v1/photos/{id}` (random id, no token, `Cache-Control: public,
  max-age=31536000, immutable`). `Profile.photo_url` is that relative path, or null. The providers' CDNs are
  never hotlinked.

### 21.6 Own names
- `PUT /v1/me/profile {first_name, last_name}` (students and teachers): the names the person sees for
  themselves from then on — `/v1/me` and every sign-in answer show `custom ?? HolliHop` — stored in
  `first_name_custom` / `last_name_custom`, which the sync never writes (D25). null clears one, back to
  HolliHop's — for HolliHop people only; a registered student needs both. Teachers', admins' and parents'
  views, and Telegram messages, keep HolliHop's names (staff work from HolliHop).
- `Profile` gains `status` (`enrolled` | `registered`), `phone` (the login phone, E.164, or null), `email`
  (theirs, or null), `google` and `telegram` (an account is linked), `has_password` (their own password, not
  the default one) and `photo_url`.
- `GET /v1/app/config` gains `signup` (email codes), `reset` (SMS), `email`, `google`, `telegram` and `apple`
  (booleans); the web and the phone app show those options only when true. It also has `web_origin` (21.7).

### 21.7 Google and Telegram from the phone app
- The phone app (`makonbook-mobile`, link scheme `makonbookmobile`) runs the same two flows in the phone's
  browser and must get back out of it. It asks with the return value **`app`** (not a path, so never one of the
  web's): `GET /v1/auth/google/start?return=app`, `POST /v1/auth/telegram/start {purpose, return: "app"}`.
- The callbacks then answer, instead of the 302 to the web's page, a small HTML page (`200`, `no-store`, no
  referrer, a CSP that allows nothing but its own styles) that opens the app by itself (a meta refresh) and
  offers the same link as a button, because browsers don't always follow a redirect into another app:
  `makonbookmobile://auth/google?ticket=…`, `makonbookmobile://auth/telegram?ticket=…` (signin),
  `makonbookmobile://phone?ticket=…` (verify), or the same with `?error=` and the web's codes
  (`google_denied | google_failed`, `telegram_denied | telegram_failed`). Tickets are traded exactly as on the
  web (`POST …/ticket`, `POST /v1/me/phone/telegram`); a ticket in a link is single-use and short-lived like any.
- Google's start sets a cookie its callback reads, and the callback is on `WEB_ORIGIN`, so the app must open
  the start there too (`${WEB_ORIGIN}/v1/auth/google/start?return=app`), not on the API's own host. It learns
  the address from `GET /v1/app/config` → **`web_origin`** ("" when neither Google nor Telegram is configured).
  A Google callback without its cookie can't know the app started it and falls back to the web's page.
- Nothing new to configure at Google or Telegram: the redirect URIs are the same.

### 21.8 Deleting an account
- `DELETE /v1/me` → `204`: the signed-in person removes their own account for good (the app stores require a
  way to do it inside the app). Only an account the person made (`status: registered`), with or without a phone
  or their own password. In one transaction: the photo, the Google, Apple and Telegram links, every session and
  the credential go, then the student and everything they did (attempts, reviews, games, decks, goals,
  roadmaps, XP…), the same removal as folding a web account into a teacher (`people.MergeSelfStudent` with no
  target). No grace period and no way back; the email, number and linked accounts can start a new account.
  What they answered (45) and their waiting texts go too, and a Sign in with Apple is revoked at Apple afterwards (21.9).
- An enrolled student or a teacher (one the office added too): `403 school_account`. They are HolliHop's and would come back with the next
  sync; the office removes them there.

### 21.9 Sign in with Apple
- For the phone app on iPhones, where Apple requires it beside Google and Telegram. `APPLE_CLIENT_ID` (the
  app's bundle id, `uz.makonbook.app`; several separated by commas; empty = off, `503 apple_unavailable`).
  `GET /v1/app/config` → `apple`.
- No browser and no ticket: iOS shows Apple's sheet and gives the app an identity token; `POST /v1/auth/apple
  {identity_token, first_name?, last_name?, device_id?}` → a login. The token is checked here: signature by
  Apple's keys (`https://appleid.apple.com/auth/keys`, kept an hour), issuer `https://appleid.apple.com`,
  audience (one of `APPLE_CLIENT_ID`), expiry, `sub`; anything wrong is `422 invalid_ticket` (why goes to the log).
- Who signs in: the linked account (`apple_links`, by `sub`); else whoever active has the token's verified email,
  with Apple linked; else a new registered student with no phone (the names sent in the body, since Apple gives
  them to the app only the first time and never in the token; else the email's first part, else "Student"; the
  email if shared, which may be a private relay address). Then 21.4 as for anyone without a phone.
- Links move with a merge (21.4) and go with a deleted account (21.8). Signing in needs no client secret.
- **Revoking** (Apple asks for it when an account is deleted): with the owner's key (`APPLE_TEAM_ID`, `APPLE_KEY_ID`,
  `APPLE_PRIVATE_KEY`, the .p8 file; all or none) the API trades the sign-in's one-time code
  (`authorization_code`, which the app sends beside the identity token) for a refresh token, in the background, and
  keeps it with the link (`apple_links.refresh_token`, `client_id`; of no use without the key). Deleting the account
  leaves a note in the same transaction (`apple_revocations`: the token, the app, and the SHA-256 of Apple's id for the
  account, which names nobody) and
  never waits for Apple. The worker revokes what is due each minute; what fails is tried again after two minutes, four,
  eight … up to a day, thirty times, about three weeks. Apple has one permission for each person and app, so someone who
  signs in with Apple again before that takes the note back: revoking the old one would end the new one. For someone whose sign-in left no token (an older app, or
  before the key), `DELETE /v1/me` takes a new code, `{apple_authorization_code}`, good for five minutes; nothing in the
  body can stop the deletion. Without a key, or without a token and a code, the account is deleted as before and the
  log says that nothing was revoked, naming nobody.

### 21.10 Changing the email
- Everybody signed in, the school's own people too (31 Dec 2026): `POST /v1/me/email/start {email}` sends a code to the
  new address, `POST /v1/me/email/verify {email, code}` makes it theirs → the profile. The codes, tries and limits are
  21.2's, counted together with it.
- A code is for one thing: one sent for a change is kept with the person (`email_codes.person_kind`, `person_id`, 00111),
  can't sign anybody in, and is no one else's; a sign-in code can't change an email (`410 code_expired` for all of these).
- Their own address: `409 email_same`, before anything is sent. One that another active account has: `409 email_taken`,
  only once the code is right, so that nobody can ask who has an account. One of somebody who left becomes theirs.
- The address they had is told by an email. Sessions stay; Google, Apple and Telegram links too.

## 22. Roadmaps (built)

SAT MAKON's curriculum as a route for each student: a **course** per subject and level (`math-foundation`,
`math-pre-sat`, `math-advanced`, `english-…`), each a run of **countries**, each country a few **units** (a
university stop), each unit a few **lessons**. A lesson has notes, examples and common mistakes to study, a
**level check** and **homework sets**, drawn from the approved question bank and graded on the server. Built in
`internal/roadmap` (the curriculum, assignment, progress, onboarding, assessments) with the bank's side in
`internal/practice/bank.go`. The web shows it; the phone app doesn't yet.

### 22.1 The curriculum
- It is **SAT MAKON's own material and is never committed** (the repo is public): one JSON file per course,
  `{subject, level, countries: [{id, name, units: [unit ids]}], units: [{id, title, domain, summary, stop:
  {university, city, country}, lessons: [{id, title, skills, prerequisites, minutes, objectives, notes,
  examples: [{problem, steps, answer}], common_mistakes, level_check: {questions, mix: {easy, medium, hard},
  skills}, homework: [{title, skills, difficulty, questions}]}]}]}`. Notes and examples are in the content
  format (9.2). Skills are the digital SAT's names (`practice.Taxonomy`); tests use a made-up course.
- `makonbook curriculum import <file or folder>…` checks everything before storing anything: unique unit and
  lesson ids, the countries listing every unit once and in the units' order, each level check's mix adding up
  to its questions, homework with a title, skills, a difficulty and questions, skills never empty, no course
  twice, and **no lesson id in two courses** (stored ones included). Each course whose content changed becomes
  a new row in `curriculum_versions` (jsonb, with its hash); the latest is live at once. **Progress is keyed
  by lesson id**, so a new version keeps it.
- Then (and on `makonbook curriculum coverage`) it prints the **coverage report**: for every level check and
  homework set, the approved questions of its skills at each difficulty asked (`have/want`), at any
  difficulty, `SHORT` where the bank can't fill it as asked, and skills no approved question has.
- Skills match the bank's in any case; a name the bank splits ("Command of Evidence") stands for each of its
  parts ("… (Textual)", "… (Quantitative)").
- Country ids map to ISO codes for flags: uzbekistan uz, south-korea kr, japan jp, singapore sg, turkey tr,
  germany de, switzerland ch, united-kingdom gb, canada ca, united-states and usa us; any other, null.

### 22.2 Who follows which course
- **Enrolled students**: one roadmap per course their **current groups' disciplines** teach (`source:
  group`, `group_name`): the subject from MATH or ENGLISH (or ENG), the level from FOUNDATION, PRE SAT
  (PRE-SAT, PRESAT) or ADV (ADVANCED), as words. A discipline that names the subject but no level (e.g. "SAT
  MATH") takes the level from HolliHop's group level (`groups.level`, the same words; D38); without a subject,
  or still without a level, none. Several groups of one course give it once. Every unit is theirs.
- **Registered students**: the roadmaps onboarding gave (`roadmap_choices`, `source: onboarding`). **Free**:
  only the **first country's units** are open (`free_units`); the rest are locked `enrolled_only` whatever
  the progress. Once they enrol, their groups decide (their progress comes with them).
- **Teachers**: none. A course never imported gives no roadmap until it is. The list is math first, then by level.
- Behind `auth.RequireContent`: a registered student without a phone gets `403 phone_required` from the
  roadmaps and assessments (onboarding works without one).

### 22.3 Onboarding (registered students)
- `POST /v1/me/onboarding {graduation ("2027" … "2034" | "graduated"), sat_dates: [dates] (empty: not
  decided), current: null | {total: 400–1600} | {math, rw: 200–800}, target: {total, math, rw}, focus: math |
  english | both, schedule: {days: [mon … sun] (≥ 1), minutes: 15 | 30 | 45 | 60}, university_id (optional: the
  dream university, section 24.3), placement (optional: `{math, english}`, each foundation | pre-sat |
  advanced, from the phone app's Level Check)}`. Scores are multiples of
  10 and `target.total = target.math + target.rw`; anything else is `422 invalid_onboarding` with a message.
  Anyone else gets `409 not_needed`.
- It stores the answers (`onboarding`), sets the goals (9.6: the two targets, and `exam_date` = the first SAT
  date from today on, or null) and gives a roadmap per subject in focus: at the level `placement` gives that
  subject, when it gives one (the phone app asks the questions and offers its Level Check before there is an
  account, and sends both once there is one: a test just sat comes before a score remembered); otherwise at
  the level of that section's current score: **below 500 Foundation, 500–690 Pre-SAT, 700+ Advanced**; a
  total counts half for each; no score, Foundation. Sending again replaces the answers and those roadmaps;
  progress stays. It answers
  `{profile, roadmaps}`. `GET /v1/me/onboarding` reads the answers back (404 before).
- `Profile.onboarded`: registered students, whether they have sent it; always true for everyone else.

### 22.4 Progress, open and locked
- The **first lesson** is open; each later lesson opens once **the lesson before it in course order** is done
  (`lock: previous`). A lesson is **done** when its level check was **passed (best ≥ 70 %)** and **every
  homework set was finished, at any score**. A unit is done when its lessons are. Free accounts: units past the
  first country are `locked` / `enrolled_only` (22.2).
- `GET /v1/me/roadmaps` → summaries: counts of lessons and units done, `current` (the first lesson not done,
  even if locked; null when all are), `free_units`. `GET /v1/me/roadmaps/{id}` adds the countries (with
  codes) and the units and lessons with their status, lock, best level check and homework done. 404 when it
  isn't one of theirs.
- `GET /v1/me/roadmaps/{id}/lessons/{lessonId}` → the lesson's content, its level check (mix, pass percent,
  best, attempts newest first, the open one) and homework sets (done, the latest finished attempt, the open
  one). A locked lesson stays hidden: `403 lesson_locked`, or `enrolled_only` past the free limit.

### 22.5 Level checks and homework
- `POST …/lessons/{lessonId}/assessments {kind: level_check | homework, index}` returns the **unfinished** one
  of that kind and set if there is one, else makes one (`roadmap_assessments`, at most one open per set):
  approved questions of the set's skills, the level check's mix (homework: its difficulty), **preferring
  questions the student hasn't had in any roadmap assessment**. In order: unseen at the difficulty asked, at
  the neighbouring difficulty (easy ↔ medium ↔ hard), at any difficulty (unestimated too); then the same among
  those seen; still short, fewer questions (never none: `409 no_questions`). Random within each step;
  ordered easy to hard. A finished homework set can be practised again and stays done; a level check can be
  retaken, with new questions where possible. Locked lessons: 403 as above.
- An open assessment has no keys or explanations. Figures come as signed links (6 h) to the files practice
  publishes (`p/img/`), copied there on first use for questions in no published test (`figure_files`).
- `PUT /v1/me/assessments/{id}/answers {answers}` saves as the student goes (each replaces that question's;
  null clears); `POST …/submit {answers}` saves and **grades exactly like practice** (`PackageQuestion.Correct`):
  `percent` rounded down, `passed` = ≥ 70 for a level check (always for homework), `lesson_done`, and per
  question the answer given, right or not, the correct answer (letter or first accepted form) and the
  explanation; the questions then carry their keys. Either after submitting: `409 finished`. Other people's
  assessments are 404.
- A merge (21.4) moves the registered student's assessments and choices, and their onboarding when the other
  has none.

### 22.6 Tables
```
curriculum_versions (subject, level, version, content jsonb, content_hash, imported_at)   PK (subject, level, version)
onboarding          (student_client_id PK, answers jsonb, updated_at)
roadmap_choices     (student_client_id, roadmap_id, created_at)                           PK both
roadmap_assessments (id uuid, student_client_id, roadmap_id, lesson_id, kind, homework_index,
                     question_ids uuid[], answers jsonb, created_at, finished_at, correct, total, percent)
figure_files        (key PK, file → practice_published_images)                            practice's
university_logos    (slug PK, content_type, body bytea, sha256, updated_at)               22.7
```

### 22.7 University logos (D36)
- Used with the universities' permission; trademarks, so **never committed**. They sit in `logos/` beside the
  curriculum files on the server, one per university, named `<slug>.svg|.png|.webp`, where the slug
  (`roadmap.Slug`) is the stop's university name in lower case, accents folded to ASCII, each run of anything
  but letters and digits a `-`, trimmed ("Queen's University" → `queen-s-university`).
- `curriculum import` loads the logos whose slug is a university of the imported courses or a stop of the live
  Foundation course (41.3, which shows these logos too): the bytes decide (an
  SVG must be well-formed XML with an `<svg>` root; PNG and WebP must decode), at most 1 MB. A changed file
  replaces the stored one; the same one is left alone; anything else is skipped with its reason. It lists the
  universities still without a logo; `curriculum logos` lists every university's slug (the Foundation course's
  stops after the courses') and whether it has one.
- `GET /v1/logos/{slug}` (no sign-in): the bytes with their type, `ETag` = the sha-256, `Cache-Control: public,
  max-age=86400`; every answer (404 too) carries `X-Content-Type-Options: nosniff` and `Content-Security-Policy:
  default-src 'none'; style-src 'unsafe-inline'; img-src data:; sandbox`, so an SVG opened on its own runs
  nothing.
- `stop.logo_url` on each unit of `GET /v1/me/roadmaps/{id}`, and `current.logo_url` in the summaries:
  `/v1/logos/{slug}?v=<first 8 of the sha>` (relative, the API's origin; a new logo is a new URL), or null.

### 22.8 The question bank (built, for the web)
Students practise outside their roadmap, open to every student with a phone (no daily limit); teachers too, for themselves (9.7).
- **Topics and questions:** `GET /v1/me/practice/topics` (the domains and skills with their approved
  questions) and `GET /v1/me/practice/questions` (the teachers' search, each question marked `done`).
- **Practice sets** (`POST /v1/me/practice/sets`): chosen skills (none: the whole subject), a difficulty (easy,
  medium, hard or mixed), how many, unsolved only, shuffled or easy to hard; or questions picked by id. Two
  modes: a **rush** (1–50 questions, an optional time a question, graded when handed in) and **at one's own pace**
  (up to 200, untimed, each question checked as it is answered: `POST /v1/me/assessments/{id}/check` grades it,
  records it, and gives the key and explanation; once per question, and its answer can't change afterwards; only
  for own-pace practice sets, so no key of a level check or homework leaks). A set is an assessment of kind
  `practice` (`roadmap_assessments.practice`); one unfinished at a time (`409 practice_open` gives it back);
  sets touch no roadmap progress or assignment.
- **Answers** (`question_answers`, D43): every answer to a bank question in a level check, homework or practice
  set, graded with the same rule as the set, written on submit and on each check; a discarded set keeps its
  answers. Mock tests aren't counted (their answers stay on the device and in the attempt). `makonbook practice
  backfill-answers` fills it from assessments finished before it.
- **Analytics** (`GET /v1/me/practice/stats`, school time): per subject the approved questions, attempted and
  solved (right at least once) and solved per skill; questions attempted, accuracy (right answers / answers),
  saved questions, the streak (days in a row with an answer), the last 8 weeks by right and wrong and difficulty;
  per subject accuracy by domain, and by difficulty with the average time, beside the site-wide figures (cached
  10 minutes, shown from 100 answers).
- **Saved questions** (`saved_questions`): a bookmark on a bank question (`PUT`/`DELETE
  /v1/me/practice/saved/{id}`, `GET /v1/me/practice/saved`), not the tests' "Ask later".

## 23. Assignments and notifications (built, for the web)

Teachers give their groups work with deadlines (D37): the reference's Homework, Level Checks and Exams tabs,
fed by SAT MAKON's own bank, curriculum and mock tests. Built in `internal/assignments` (assignments, drawing,
results, notifications) on `internal/roadmap`'s assessments (it draws with `roadmap.Service.Draw`, starts a set
with `StartAssigned` and lays out a group's progress with `GroupProgress`) and `internal/practice`'s attempts and
bank (`ApprovedQuestions` for the swap list). The admin panel has no part in it: **every current teacher of a
group** (on its schedule now or later, as `TeachesGroup`) may give, change, close and delete its assignments and
see its results; another teacher gets `403 forbidden` for an assignment of that group (`404` when there is no
such assignment), and students get `403` from every teacher endpoint.

### 23.1 Kinds
- **Homework** may also be made from a teacher's own set (section 46: `set_id`), its questions the set's, not the bank's.
- **Homework**: a fixed, ordered set of approved questions, as many as the teacher likes (1–500: the
  ceiling only stops a slip), built from a curriculum lesson's homework set
  (`course`, `lesson_id`, `homework_index`) or custom (`subject`, `skills`, `mix`; or questions picked one by one).
- **Level check**: a curriculum lesson's level check (`course`, `lesson_id`), drawn once with the lesson's skills
  and its mix, or the teacher's own.
- **Exam**: a published mock test (`test`), full or one section (`sections`: `english`, `math` or both, a subset
  of the test's).
- Every student of the group gets the **same questions**, so the class can go over them and per-question
  statistics mean something.
- Fields: `title` (1–120 characters; defaults to the lesson's, the set's or the test's), `instructions` (≤ 2000,
  plain text), `opens_at` (default now; may be later), `due_at` (after `opens_at`), `closed_at`.
- As built: the default titles are "<lesson> · Level check", the set's title, "Homework" (custom) and the test's
  title. `subject` is the course's (curriculum), the one sent (custom homework), or an exam's first section in the
  test's order (`english` for a whole test). `skills` and `mix` are kept for the record: the lesson's level check,
  a set's skills with `{its difficulty: its questions}`, or what custom homework sent. A wrong value is `422
  invalid_assignment` with `fields` naming each (`kind`, `title`, `instructions`, `due_at`, `course`, `lesson_id`,
  `homework_index`, `subject`, `skills`, `mix`, `question_ids`, `test`, `sections`, `group_id`); a group the
  teacher doesn't teach is `403`. `PUT` takes every field; `closed: true` keeps the first closing time.
- **Status**: `scheduled` (not open yet), `open`, `overdue` (the deadline passed; work is still taken and marked
  **late**), `closed` (the teacher closed it: no more starts; work in progress can still be finished). Students see
  an assignment once it opens: open and overdue ones, and closed ones they have work on.
- Deleting is allowed while nobody has started (`409 has_work` otherwise): no assessment of it, or for an exam no
  counting attempt by a student of the group now. Its notifications go with it.

### 23.2 Drawing questions (`POST /v1/teacher/assignments/draw`)
- From a lesson's level check, one of its homework sets (each with the lesson's own mix, or the teacher's `mix`
  when it is sent), or `subject` + `skills` + `mix`: the approved questions
  of the subject with one of the skills (as 22.5 resolves them), as many of each difficulty as asked, from the
  neighbouring difficulty when short, then any; fewer when still short, never none (`409 no_questions`). With
  `group_id`, questions none of the group's students has had (in any roadmap assessment or assignment) come
  first: the questions in any roadmap assessment of the group's current students, and those given to the group
  before. Random within each step; easy to hard. A lesson that isn't in the course, or a set it hasn't, is `404`;
  a group the teacher doesn't teach `403`; a request that asks for nothing (or a mix outside 1–500) `422`.
- With `question_ids` it returns those questions in that order instead: the preview after a swap.
  `GET /v1/teacher/questions?subject=&skill=&difficulty=&q=` lists approved questions to swap in (previews, 30 at
  a time, `total`); `GET /v1/teacher/taxonomy` the domains and skills with approved counts per difficulty;
  `GET /v1/teacher/curriculum` the imported courses with every lesson's level check and homework specs.
- Teachers see questions whole: keys, accepted forms, explanations, figure links (6 h).
- `POST /v1/teacher/assignments` stores `question_ids` as sent (checked: approved, of the subject, no repeats,
  1–500). The set is never drawn again: it is the assignment.

### 23.3 Students (`/v1/me/assignments`)
- `GET /v1/me/assignments`: the assignments of the student's current groups, soonest deadline first, scheduled
  ones included (`status: scheduled` until `opens_at`: the apps show them locked, with when they open), each with its lesson (when from the curriculum), its test (exams) and `mine`: `status` (`new`,
  `in_progress`, `done`), the open or first finished assessment, `finished_at`, `late` (finished after the
  deadline), `percent`/`correct`/`total`, `passed` (a level check at ≥ 70 %; homework once done), the exam's
  `scores` and `total_score`, `tries` and `best`. Registered students and teachers get an empty list.
- `POST /v1/me/assignments/{id}/start` (homework, level check): the student's open assessment for it, else a
  new one with the assignment's questions, as a row of `roadmap_assessments` with `assignment_id` (and the
  lesson, set and course when from the curriculum; `roadmap_id` and `lesson_id` are null for custom homework).
  Then `GET /v1/me/assessments/{id}`, `PUT …/answers` and `POST …/submit` as in 22.5; the assessment carries
  `assignment` (id, title, kind, due date). A finished one may be started again for practice; **the first finished
  one is the result**, later ones count in `tries` and `best`. `409 not_open` before it opens, `409
  assignment_closed` after it is closed, `409 not_an_assessment` for an exam, `404` for a student not in the group.
  An open one is returned even after the assignment closed (work in progress can be finished); `409 no_questions`
  when every question of the set has gone from the bank. A student's `status` is `new`, `in_progress` (an open
  one, nothing finished) or `done`; `late` is against the deadline as it is now, so moving the deadline relabels
  work. Enrolled now means as `GroupStudents` (enrolment dates around today, the student active).
- **Exams** are taken as the mock test itself (the web preselects the sections): the student's attempts on the
  test, finished at or after `opens_at`, whose sections include the assignment's, count; the first finished is the
  result (late after `due_at`), `tries` how many, `best` the best total (one section: its score). Only the assigned
  sections' scores are given. Attempts are uploaded finished, so an exam is `new` or `done`, never in progress;
  attempts still count after the teacher closes it.
- **Roadmap credit** (D37): an assessment with a lesson counts in the student's roadmap like any other, so an
  assigned level check passed at 70 %+ passes the lesson and an assigned homework set finishes it. The roadmap's
  own start (22.5) continues an open assigned one for the same lesson and set rather than drawing another.
- **Times** (D37): `PUT …/answers` and `POST …/submit` take `times` (question id → seconds spent so far,
  0–21600, each replacing that question's) next to the answers; the assessment returns them. The web's runner
  counts active time per question. Whole seconds only; another question's id or a value out of range is `422
  invalid_answers`. The roadmap's own assessments take times too.

### 23.4 Results (`GET /v1/teacher/assignments/{id}/results`)
- Per student of the roster now: status, started and finished, late, the result as above, `tries`, `best`, and
  the assessment or attempt id. `GET …/results/{client_id}` gives the work itself: the first finished assessment
  with keys and explanations, or the exam attempt that counted, with its answers.
- Per question (the set's, or for an exam the assigned sections' questions of the test's latest version, in
  order): `answered`, `correct`, the `answers` given (`A`–`D` and `blank`; a grid-in: `correct`, `wrong`,
  `blank`), `avg_seconds` (null without times). `skills`: wrong and total per skill. Each assignment's `summary`:
  students, done, late, in progress, the average percent (exams: the average score).
- A teacher's own questions (46) are marked when the work is handed in, and again when the teacher corrects an answer
  (46.7): the percent follows too.
- As built: a set's questions are graded with the bank's keys as they are now, and questions gone from the bank are
  left out; an exam's are matched to each counted attempt by their place (section, module, position) in the test's
  latest version and graded with its keys, numbered from 1 over the assigned sections; a question an attempt has
  no answer for counts as blank. Skills come most wrong first, then by name.

### 23.5 Notifications (D39)
- `notifications`: one row per person and event. When an assignment is created, every student enrolled in the
  group then gets one (`kind: assignment`, the title, the deadline, a link to the tab). Every row also goes to
  the person's phones as a push notification (section 39). As built: the title "New homework: <title>" ("New level check: …", "New exam:
  …"), the body "<group> · Due 12 November, 18:00" in Tashkent time ("<group> · Opens 10 November, 08:00 · Due
  …" for one that opens later), the link `/homework`, `/level-checks` or
  `/exams`. Deleting the assignment deletes them. A merge (21.4) moves a registered student's notifications
  (deletes them when merged into a teacher); there is no foreign key to people.
- `GET /v1/me/notifications`: newest first, 100 at most, with `unread`; `PUT /v1/me/notifications/read {ids}`
  or `{all: true}` marks them read and answers `unread` (another person's ids are ignored; neither is `400
  bad_request`). Teachers get theirs since the rating (29), the term exams (35) and the support lessons (36).
  A row that is pushed only (39.4) is never in this list.

### 23.6 A group's roadmap, for its teachers
- `GET /v1/teacher/groups/{id}/roadmap`: the course(s) the group teaches (22.2, with D38's fallback to the
  group's HolliHop level) with every lesson in order, and each student's standing per lesson (`done`, `open`,
  `locked`, the level check passed and its best, homework sets done), as their own roadmap lays it out. A group
  that maps to no course gives an empty list of courses. The students' progress is read in one query.

### 23.7 Tables
```
assignments          (id uuid, group_id → groups, teacher_id → teachers, kind, title, instructions, subject,
                      course, lesson_id, homework_index, test_code, sections text[], question_ids uuid[],
                      skills text[], mix jsonb, opens_at, due_at, closed_at, created_at, updated_at)
roadmap_assessments  + assignment_id → assignments (null for the roadmap's own), + times jsonb;
                      roadmap_id and lesson_id nullable (custom homework); one open per student, lesson, kind,
                      set and assignment
notifications        (id bigserial, person_kind, person_id, kind, title, body, link,
                      assignment_id → assignments (deleted with it), created_at, read_at)
```

## 24. Universities and the dream university (built, for the web; D40)

Onboarding's main goal is a **dream university**, chosen on a globe; the SAT targets follow from it. The
universities also feed a university section later (its cards are already served).

### 24.1 The data
- Collected in the **private** repository `nazacd/makonbook-universities` (its README is the collectors'
  brief): `data/list.jsonl` (every university: id, name, country, city, location, QS place, logo),
  `data/universities.jsonl` (the whole record, collected batch by batch: tuition, living cost, aid,
  admissions with the SAT policy and percentiles, English tests, interview, deadlines, Uzbek students,
  sources), `data/countries.jsonl` (currency, study visa, refusal rate for Uzbek nationals, work rights,
  minimum wage, post-study work) and `logos/` (square, padded for a circle; SVG or PNG). Never copied here.
- An id is the **slug** of the English name, as `roadmap.Slug` makes it, so the roadmaps' universities match.

### 24.2 The import (`makonbook universities import <checkout>`)
- Checks everything first (ids, ISO country codes, list reasons, locations, QS ranks, logos: an SVG with an
  `<svg>` root or a square PNG, at most 1 MB) and stores nothing unless all of it passes, listing every
  problem. A whole record's fields win over the list's.
- Logos go to the **uploads bucket** at `universities/logos/<sha256>.<ext>`, only when changed (needs
  `R2_UPLOADS_*`); then the rows in one transaction. A university gone from the data stays, **unlisted**, for
  the students who chose it. `updated_at` moves only when something changed, so the list's version does too.

### 24.3 The API
- `GET /v1/universities` (no sign-in: the phone app asks for a dream university before there is an account):
  every listed university in the data's order: id, name, short name,
  country, city, location, QS (`rank`, the lower end of a band, and `display` as QS shows it), `logo_url`,
  `sat` (the record's admissions.sat: policy, 25th–75th percentiles, a published minimum) and `has_details`.
  `ETag` is the list's version (304 when unchanged); the apps load it once.
- `GET /v1/universities/{id}` (no sign-in): the summary, `details` (the whole record without the collectors'
  `doubts`, or null) and `country_details`. `404 not_found`.
- `GET /v1/universities` also gives each university's `facts` for browsing (24.5).
- `GET /v1/universities/{id}/logo` (no sign-in, for `<img>`): from the bucket; `logo_url` carries `?v=` (the
  content's hash), and such a URL is cached for good; the SVG headers as 22.7's.
- The **dream university** is in the goals (9.6): `GET /v1/me/goals` gives `university_id` and `university`
  (its summary); `PUT` takes `university_id`: **left out, the stored one stays** (the phone doesn't send
  it), null clears it, an id must be listed (`422 invalid_goals`). Onboarding (22.3) takes `university_id`
  the same way (`422 invalid_onboarding` for an unknown one).
- The web suggests the target from the university's SAT percentiles (US universities have them) and ends
  the student's journey at it; the API stores only the choice.

### 24.4 Tables
```
universities          (id slug PK, name, short_name, country, city, lat, lng, qs_rank, qs_display, list_reason,
                       sat jsonb, details jsonb, logo_key, logo_type, logo_sha256, listed, position, updated_at)
university_countries  (code PK, details jsonb, updated_at)
student_goals         + university_id → universities (set null if deleted)
student_saved_universities (student_client_id, university_id, saved_at)
```

### 24.5 The university section (web, built)
Every listed university, to browse: search, filters (country and continent, cost a year, aid, acceptance
rate, SAT policy, English bachelor's, public or private, the student's list) and sorts (QS rank, cost,
acceptance rate, deadline, name). The list carries, per university, `facts` read from its record (type,
website, tuition and living cost in dollars a year, acceptance rate, English bachelor's, aid, the next
intake's deadlines, region, whether it was researched in full), worked out again only when the data
changes. A university's page shows its whole record: admissions (SAT policy and the admitted middle 50 %
against the student's own score, English tests, interview, how and when to apply), costs, aid and
scholarships, and its country's student visa, work rights and post-study work, each fact with its source.
Fields not collected yet say so; nothing is guessed. Students **save universities to a list**
(`GET /v1/me/universities`, `PUT`/`DELETE /v1/me/universities/{id}`) and set one as their dream university.
The visa difficulty level the collectors suggest is not shown until SATMAKON reviews it; the facts behind it are.


## 25. The Library (built, for the web; D41)

SAT MAKON's own books, read in the app: a shelf of covers and a reader.

### 25.1 The data
- In the **private** repository `nazacd/makonbook-library` (its README says how to add a book), never copied
  here. A book is three files with one name: `books/<name>.json` (`title`, `author`, `subject`: `math` or
  `english`, `description`, `pages`), `books/<name>.pdf` and `covers/<name>.png` (or `.jpg`, `.webp`; optional).
  The name without a leading `NN-`, which only orders the shelf, is the book's **id**.

### 25.2 The import (`makonbook library import <checkout>`)
- Checks everything first (names, the JSON's fields, a whole PDF of at most 40 MB, a cover that decodes, at
  most 2 MB) and stores nothing unless all of it passes, listing every problem.
- New or changed files go to the **uploads bucket** by content hash (`library/books/<sha256>.pdf`,
  `library/covers/<sha256>.<ext>`; needs `R2_UPLOADS_*`), then the rows in one transaction. A book gone from
  the folder leaves the shelf (**unlisted**; its readers' places are kept, and come back with it).

### 25.3 The API
- Behind `auth.RequireContent` (a registered student without a phone gets `403 phone_required`); students,
  registered or enrolled, and teachers alike.
- `GET /v1/library`: the listed books in order: id, title, author, subject, description, pages, `bytes`,
  `cover_url`, `views` and `progress` (`{page, updated_at}`, or null).
- `GET /v1/library/{id}/file`: the PDF from the bucket, inline, or an attachment named after the book with
  `?download=1`; ranges and `ETag` work. The API reads the file into memory (hence the 40 MB bound).
- `PUT /v1/library/{id}/progress {page}`: 1 to the book's pages, else `422 invalid_page`. It remembers the
  reader's page; the first time, it also makes them one of the book's **views** (a view is a person, not an
  opening).
- `GET /v1/library/{id}/cover` (no sign-in, for `<img>`): `cover_url` carries `?v=` (the content's hash), and
  such a URL is cached for good.
- A merge (21.4) moves a registered student's places to the other student (the further page where both read
  a book) and deletes them when merged into a teacher.

### 25.4 Tables
```
library_books     (id slug PK, title, author, subject, description, pages, pdf_key, pdf_sha256, pdf_bytes,
                   cover_key, cover_type, cover_sha256, listed, position, created_at, updated_at)
library_progress  (person_kind, person_id, book_id → library_books, page, opened_at, updated_at;
                   PK (person_kind, person_id, book_id); no foreign key to people)
```

## 26. Competitions (built, for the web; D44)

Timed contests on SAT questions, open to every student with a phone (free accounts too), made by editors in the
admin panel. Prizes are a line of text the editor writes (`prize`); nothing else about them is built.
- **A competition:** title, description, prize, subject (math, english or mixed), a window (`starts_at`–`ends_at`),
  each attempt's time limit (`minutes`) and its questions, the same for everyone. **Source:** `bank` (drawn by
  topic and difficulty from the bank, with no one's history counting; students may have met them in practice or a
  downloaded mock test, so it suits friendly contests) or `reserved` (questions written for it, in no mock test:
  fair enough for prizes). A draft until published; publishing checks the questions (approved, of its subject,
  held by no other competition, and for a reserved one in no mock test). Once started or taken, only its words change.
- **Held questions** (`held_questions`): a published competition's questions until it ends, and a reserved one's
  from the moment they are chosen, stay out of the bank: draws, searches, practice sets, saving.
- **Strict rules:** one attempt each, ever (`roadmap_assessments.competition_id`, unique per student); an attempt is an
  assessment of kind `competition`; the server keeps the clock: the deadline is the start plus the limit or the end,
  whichever comes first, and after it (with 30 s of grace) answers are refused (`409 time_up`) and a submit keeps what
  was saved in time. Keys, explanations and per-question results stay hidden until the competition ends, even after
  submitting (the score shows at once). Attempts whose time ran out are graded with what they saved when the board is read.
- **The board:** right answers, then seconds taken within the limit, then who finished first; names shortened
  ("Madina K."). Merging accounts keeps the target's attempt where both took the same competition.
- **API:** `GET /v1/competitions`, `GET /v1/competitions/{id}`, `GET /v1/competitions/{id}/board`, `POST
  /v1/competitions/{id}/start`; editors: `/v1/admin/competitions` (list, make, change, delete untaken, publish,
  draw, reservable questions, board).

## 27. Gamification (built, for the web; D45)

Progress a student can feel between tests: XP, a level, a streak, quests and achievements. It changes no
score and no grade, and it is **computed by the server**, never by the app: phones upload work done offline,
other tabs finish tests, and every device must agree. Every student with a phone takes part, free accounts
included. There is no XP leaderboard: XP is each student's own progress; competing stays with the vocabulary
board (11.5), competitions (26) and the teachers’ rating (a later section).
- **The ledger** (`xp_events`): one row per thing done, keyed by `source_key` and unique per student, so a
  retried upload or a second submit awards nothing twice. `happened_at` is when the work was done (an
  attempt's `finished_at`, a review's `reviewed_at`), not when the server heard of it, so a day studied
  offline counts for that day. Sources and amounts:

  | Done | XP | Key |
  |---|---|---|
  | A mock test attempt uploaded (9.5) | 30, plus 1 per right answer | `attempt:<id>` |
  | An assessment submitted: a level check, a homework set, an assignment, a practice set | 15, plus 1 per right answer; a level check passed +20; an assignment finished before its deadline +10 | `assessment:<id>` |
  | A competition attempt submitted | 50, plus 1 per right answer | `assessment:<id>` |
  | Word reviews (11.4) | 1 per review, at most 40 a day | `vocab:<day>` (the day's row is updated) |
  | Game rounds (11.4) | 2 per right answer, at most 100 a day | `games:<day>` |
  | A page read in the Library (25) | 5, once a day | `read:<day>` |
  | Marked present or late at a lesson in the app (8) | 10 | `attendance:<session id>` |
  | A roadmap course finished (every lesson done) | 200 | `graduation:<roadmap id>` |
  | Top three in a competition's final board (settled by the worker once it ends, `competitions.settled_at`) | 100, 60, 40 | `podium:<competition id>` |
  | A quest finished | its reward | `quest:<code>:<period start>` |

- **When it is written:** right after the feature's own transaction commits (a retry or a crash in between
  loses only the XP, and the backfill writes it from history); never inside it, so XP can't fail a submit.
- **Levels:** the XP a level starts at is `25 × (L − 1) × (L + 2)` (level 2 at 100, 5 at 700, 10 at 2,700, 25 at
  16,200); titles Starter (1), Learner (3), Scholar (5), Strategist (8), Specialist (12), Expert (18), Master (25).
- **The streak:** a day in Tashkent with any XP is active (`student_days`). The current streak counts back from
  today, or from yesterday when today has nothing yet (then it is "at risk", and Mako says so); the best is kept.
- **Quests**, legible and few, in Tashkent days and Monday weeks (`quest_progress`): daily, *10 right answers*
  (30 XP), *10 words reviewed* (30), *one test or assessment finished* (40); weekly, *60 right answers* (90), *60
  words reviewed* (90), *5 active days* (120). Progress comes from the same events; finishing one awards its
  reward at once. A day's or week's quests are made when first touched or read.
- **Achievements** (`student_achievements`, once each), in three tiers that the web frames differently
  (advancement, goal, challenge), a few secret until earned. Getting started: First Step (1 XP), Pencil Age
  (first mock test), Getting Words (first review), Open Book (first page read), Front Row (first lesson scanned
  in), Dream Set (a dream university). XP: Momentum (500), Four Digits (1,000), Scholar (level 5), Double Digits
  (level 10). Streak: Three-Day Spark, Week Warrior, Month of Momentum, Unbreakable (3, 7, 30, 100 days),
  Weekend Scholar (both weekend days), Comeback (back after two weeks away; secret). Answers: Century, Five
  Hundred, Two Thousand, Ten Thousand. Tests: Marathon (10 mocks), Perfect Set (100 % on 10+ questions), On
  Target (a mock at or above the target), 1500 Club, Full Marks (1600; secret). Words: Wordsmith (500 reviews),
  Lexicon (2,000). The clock: Night Owl (after midnight), Early Bird (before 7; both secret). Quests: Quest Habit
  (5), Quest Regular (25), Full House (all three dailies in a day), Clean Sweep (all six in a week). The world:
  Bookworm (reading on 10 days), Regular (20 lessons), Contender (a competition), Podium (top three in one),
  Graduation (a roadmap course finished), Sniper (20 right in a row inside one test or assessment), Pair of Aces (a
  Pairs round with no mistakes). For these the ledger keeps a little about each event: the share right and the
  number of questions, a mock's total, the units behind a day's aggregate, the longest run of right answers.
- **API:** `GET /v1/me/gamification`: `xp_total`, `xp_today`, `level`, `level_title`, `level_floor`,
  `next_level_xp`, `streak` (`current`, `best`, `active_today`, `at_risk`, the last 14 days), `quests` (daily and
  weekly, each with progress, target, reward and `done_at`; `resets_at`), `achievements` (every one, with
  `unlocked_at` or progress towards it), `recent` (the last 12 events), `leveled_up_today`. Students only.
- **Backfill:** `makonbook gamification backfill` writes the ledger from what already happened (attempts,
  assessments, reviews, games, reading, attendance), with the same keys, so students don't start at zero at
  launch and running it twice changes nothing.
- Not built: a leaderboard by XP, buying anything with XP, teachers' or parents' views (the parents' app may show
  the streak later).

## 28. Mako's room (built, for the web; D46)

The mascot's study room (the old MakonBook's MakonRoom), which fills with what the student earns: a place to
see progress as things, not only as numbers. **Cosmetic and nothing else:** it changes no score, no grade and
no XP, and nothing is bought with XP; an item is open or it isn't. Every student with a phone has one, free
accounts included. Teachers have none.
- **Slots and items** (in code, `internal/gamification/room.go`; the web draws each by its `code`). Six slots,
  one item in each at a time. Every slot has a default that is there from the start; the others unlock when
  a figure of section 27 reaches a target, and stay open while it does:

  | Slot | Default | Unlocks |
  |---|---|---|
  | Wallpaper | Lavender wall | Atlas ikat (level 3), Girih tiles (a 7-day streak), Starry night (level 8) |
  | Wall art | Study board | Suzani (100 word reviews), Registan print (level 5), World map (1,000 XP) |
  | Rug | Round mat | Bukhara gilam (a 3-day streak), Atlas runner (5 quests) |
  | Furniture | Study desk | Tapchan and choynak (15 quests), Scholar's desk (level 10) |
  | Light | Floor lamp | Chiroq lantern (25 quests), Globe (500 word reviews) |
  | Plant | Cactus | Tulips (250 word reviews), Pomegranate tree (level 12) |

  The streak is the best ever kept, so an item doesn't lock again when a streak breaks.
- **The layout** (`room_layouts`: the chosen item per slot, and the items already shown as new). The server
  accepts only an item that exists, belongs to the slot and is unlocked; a stored item that is unknown or locked
  (a backfill that lowered the figures, an item removed from the catalogue) reads as the slot's default. An
  account merged into another (21) brings its layout unless the other has one.
- **New items:** an item unlocked since the room was last marked seen is `is_new` (never a default). The web
  says so once, in a toast and in the room, then marks the room seen.
- **Trophies:** the achievements earned (27) stand on the room's shelves. The room has no data of its own for
  them: the web reads `GET /v1/me/gamification`.
- **API** (students only): `GET /v1/me/room` (`level`, `items_unlocked`, `items_total`, `slots`, each with its
  items: `code`, `name`, `blurb`, `unlocked`, `equipped`, `is_new`, and `requirement` with `key`, `target`,
  `progress`, `label`, null for a default); `PUT /v1/me/room/slots/{slot}` with `{ item }` places one (422
  `invalid_room_item`, 403 `room_item_locked`); `POST /v1/me/room/seen`. Each answers the room.
- Not built: visiting another student's room (the old friends list and friend codes didn't come over), items
  for Mako himself, items given by staff, seasonal items.

## 29. The teachers' rating (built, for the web; D47, D48; weekly from the Monday the office sets: 29.12, D77)

What a teacher thinks of a student's lessons, as a number that moves: one signal beside the test scores, not a
replacement for them. A teacher rates each student after a lesson; from a month of ratings every student has a
figure and, with enough of them, a place on the school's board. It changes no score, grade or XP.
- **A rating** (`lesson_ratings`): one per group, student and lesson date (the school's date), on five things,
  each 0 to 10 in halves: **homework, progress, activity, attendance, behavior**; and a comment of at most 500
  characters, which the student reads. Its mean is the five's average. Whoever of the group's teachers saves it
  last is its teacher.
- **Who and when:** a teacher of the group (the same test as assignments, 23), for a student enrolled in it now,
  **on a day the group has a lesson** (29.7) and **from that day until the Sunday of its week, 23:59** in school
  time (31 Dec 2026; before, until that day's midnight); never for a future date. Until then it can be changed or
  taken back; after it, it stands. `edit_days` (29.6) after the lesson, where that is later than the Sunday.
  409 `not_lesson_day`, 409 `rating_closed`. In a week that is rated as a whole (29.12) a single lesson can be rated
  all the same, and nothing is due for it by itself.
- **Open is not the same as in time:** where a lesson's ratings are due one by one (29.7), they are due by the end of
  the lesson's own day and `edit_days` after it, as before; one given later counts everywhere, but its fine stands
  until an admin waives it.
- **A hint, not a rule:** where the app's attendance (8) was taken for that lesson, the sheet says who was
  present, late or absent, and the web suggests the attendance score from it. The teacher decides.
- **The month** (school time, by lesson date), computed on read:
  - per student and group, a running figure: the first rating's mean, then each next one weighs **0.4** and what
    came before 0.6, in lesson order;
  - a group **counts** with at least **2** ratings in the month;
  - the student's rating is the mean of the groups that count (while none does, of all of them, as a first idea);
  - with at least **2** groups that count the student has a **place**. The board orders by rating, then by more
    ratings, then by name, and shows the first **30** as a first name and an initial ("Madina K.", a second one
    "Madina K. 2"). Deactivated students aren't on it.
  These are the old MakonBook's defaults, and settings (29.6); the API tells them (`rules`), so no client
  repeats them.
- **Who sees what:** an enrolled student sees their own figure, groups, ratings and comments, and the board;
  teachers see the board and their groups' sheets. Free accounts have no groups and get 403 `enrolled_only`.
  Nobody outside sees anything.
- **Notifications:** a student rated for the first time for a lesson is told (23.5, kind `rating`, to `/rating`);
  a change tells nobody.
- **API:** `GET /v1/me/rating?month=YYYY-MM` (`mine`: `rating`, `rank`, `eligible`, `ratings`, the month's mean
  per criterion, `groups`; `board`, `participants`, `history`, `months`, `rules`). Teachers: `GET
  /v1/teacher/groups/{id}/ratings?date=` (the sheet: students with that lesson's rating, the app's attendance and
  their month in the group; `editable`, the `window`, `lesson_days`, `rated_days`), `PUT
  /v1/teacher/groups/{id}/ratings/{date}` with `{ ratings: [{ client_id, the five, comment }] }` (422
  `invalid_rating`, 409 `rating_closed`), `DELETE …/{date}/{client_id}`, `GET /v1/teacher/rating/board?month=`.
- An account merged into another (21) brings its ratings, what was due for it and its term grades, where the
  other has none for the same lesson (or group, year and term).

### 29.6 The rules as settings
`rating_settings`, one row; the `rating` right (13.1) changes it in the panel (`GET|PUT /v1/admin/rating/settings`), and every
answer to students and teachers tells the rules as they are. The newest rating's weight (0.4), ratings for a
group to count (2), groups for a place (2), the board's length (30), days after a lesson that its due ratings are
still in time (`edit_days`, **0**), a required group's lessons a week that must be rated (**3**), the fine (**5,000 UZS**), the hour of
the evening reminder (**21**). The Monday weekly ratings begin on (`weekly_from`) is changed by itself (29.12). A change applies from then on: months are computed with the rules of the moment,
and a fine keeps the amount it was made with.

### 29.7 Lesson days, and what is due
- **Lesson days** are the group's schedule from HolliHop (`schedule_items`, what attendance runs on), with the
  admins' changes over it (`rating_exceptions`): a day **cancelled** (a holiday, the teacher away) or a lesson
  **added**. Changes are for today and later; a past lesson is dealt with by waiving its fines.
- **Required groups** (`rating_groups`): nothing is due for a group until an admin of its branch switches it on.
  A group that isn't on can still be rated, on its lesson days.
- **What is due** (`rating_obligations`): for a required group, the **first three lessons of each Monday-to-Sunday
  week** must be rated, for every student **enrolled before that day**. The rows are written on the lesson's own
  day (by the worker, every ten minutes, and when the teacher opens the sheet) with that lesson's teachers (the
  schedule's for that weekday; for an added day without one, everyone on the group's schedule), and **never
  afterwards**: a day the worker didn't run leaves nothing due, so nothing is fined for it.
- The teacher's sheet says whether the lesson must be rated (`required`), who it is due for (`due`), and when it
  closes (`closes_on`).

### 29.8 Missed ratings and fines
- **Settling** (the worker, and `POST /v1/admin/rating/settle`): when a lesson's time is over (its own day and
  `edit_days`), each rating that was due and not given becomes a fine (`rating_penalties`, the amount of the settings at that moment, `open`), once.
  A lesson cancelled before then isn't billed.
- **Review:** an admin of the group's branch waives a fine with a note, or opens it again
  (`POST /v1/admin/rating/penalties/{id}/review`). Nothing is deleted.
- **Several teachers:** a lesson with more than one teacher on the schedule is their shared duty: the fine is
  split between them equally, in the teachers' own lists and in the per-teacher totals.
- **Teachers see theirs:** `GET /v1/teacher/rating/missed?month=` (each fine with the group, the student, the
  status and their share; what is still to pay).
- **The month for admins:** `GET /v1/admin/rating/report?month=&office_id=`: by day what was due, given and
  missed; by teacher the fines and what is to pay; every fine. `GET /v1/admin/rating/penalties.csv` is the same as
  a sheet (a line a fine, then a line a teacher).

### 29.9 The reminder and the daily summary
- **21:00** (school time, a setting): each teacher who still has ratings due today gets one notification (23.5,
  kind `rating`): how many are missing, and that they close at midnight. Once per teacher and day
  (`rating_reminders`).
- **The day after:** once a lesson date has closed and is settled, the admins' Telegram chat gets one message for
  it: due, given, missed, the fines to review, a link to the panel's report (`rating_daily_reports`, once a date;
  an outage is caught up for 90 days).

### 29.10 Kept off the board
An admin can keep a student off the board (`rating_hidden`; `GET /v1/admin/rating/hidden?q=`,
`PUT /v1/admin/rating/hidden/{client_id}`). The student keeps their figure and their page, with `hidden: true`
and no rank; the others move up.

### 29.11 Parents
`GET /v1/parent/rating?month=` (a parent's token, 12): the child's month as the student sees it, with the board
always empty, and the term grades (30). The phone app's parents' screens show it.

### 29.12 Weekly ratings (built; D77)
From the Monday the office sets a teacher rates each student **once a week**. Until then everything above holds as it is.
Built in `internal/rating` (`weeks.go`: what a week is and the teachers' side, `weekops.go`: the worker's, `suggest.go`,
`weekadmin.go`); migration 00099.
- **The switch** (`rating_settings.weekly_from`, null at first): `PUT /v1/admin/rating/weekly {from}`, a Monday **still to
  come** (422 otherwise), or null to take it back. Once it has come it stays (`409 weekly_started`): a week is never
  counted by both rules. The lessons before it are settled by 29.7 and 29.8, however late they close; for the ones from
  that Monday on nothing becomes due by itself, which the **database** enforces too (a trigger on `rating_obligations`), so
  not even an older worker put back can.
- **A weekly rating** (`week_ratings`): one per group, student and week (Monday to Sunday, school time): the five things
  and a comment. The teacher gives whole numbers **0 to 5**; they are kept as before (halves of 0 to 10: a point is two of
  ten), so the board, the month and old ratings compare. Whoever of the group's teachers saves last is its teacher.
- **When:** from the day of the group's first lesson of the week until Sunday's midnight, or `edit_days` later. Fewer extra
  days count **from the next week on**: a week begun keeps those it was given (`rating_weeks.edit_days`); more count at once.
- **The week's lessons** are HolliHop's lesson days (`lesson_days`: holidays and called-off lessons are gone), with the
  admins' changes over them (29.7). The sync writes down which days it has read, those without a lesson too
  (`lesson_days_read`; an empty answer over three weeks reads nothing). In a week it hasn't read, the schedule's days can be rated on,
  but nothing is due.
- **A week counts only when it is certain what happened in it. In doubt nobody is fined**, and the summary, the panel and the
  teachers' lists say why (`not_counted`):
  - `week_off`: the office marked the week as off (`rating_weeks_off`), for a branch or (an admin of every branch) the whole school:
    a week to come, this one, or the one just past until it is settled;
  - `days_unknown`: one of the seven days wasn't read by the sync after it was over. The settling **waits** for that until 24 hours
    after its usual time (Tuesday, 12:00); nobody can rate the week in that time. Or the days weren't known in the week's last 3
    hours, so nobody was told what is due: then it doesn't wait;
  - `worker_down`: the worker didn't look at the week in its last 3 hours (an outage, an older version put back);
  - `teachers_unknown`, for one group with a rating missing: nobody wrote down who taught one of its lessons, or HolliHop names no
    teacher for any of them (a single lesson without a teacher is left out of the count). The summary names these groups, ten
    at most.
  The first three are decided once, as the settling begins (`rating_weeks`), and a week not counted has no figures anywhere.
- **A mark taken back** (until a week after the usual settling): the week is counted, at its usual time, or at the worker's next round
  when that has passed (the summary then says so). What is due is kept all the while and only the settling looks at the mark; there
  are no reminders while it is there. **Nobody is ever fined for a week they were told is off** (`toldOff`, from the log below):
  - taken back while the week is open, everything is due again from then on, and the teachers of the groups get a notice that the
    week counts after all; those with students missing are asked to rate them, with the deadline. With **less than 24 hours** (`TimeToRate`) left, nobody is fined for that week, and
    the notice says so;
  - when the mark **stood as the week closed**, taking it back counts the week for the figures only: missing ratings are missed, with
    no fine, ever;
  - a mark made only **after** the week had closed told nobody anything: taken back, the fines are as if it had never been made.
  `pays` is false in such a week. The panel says before the button is pressed which of these it is, and how many ratings would become
  fines. Every mark and every taking back is kept with who, when and why (`rating_weeks_off_log`) and shown on the week.
- A week is closed only when none of its rows is open, whichever worker comes first.
- **Any rating in the week counts**: the weekly one, or one of any lesson. **The week's grade**, 0 to 5 with one decimal: the
  mean of the weekly rating's five, else of the week's lessons' ratings.
- **Due** (`week_obligations`): in a group that is switched on, each student of the group who **joined before the week's
  last lesson** (`enrollments.joined`: a renewal is no new student). Not due:
  - a week without a lesson, or a student with none on their own days;
  - a student **absent from every lesson** of theirs. The attendance is the app's, by the rule of the parents' alerts (43.4:
    absent by somebody's hand, or in an attendance that looks taken), or an absence in HolliHop (8.7); a lesson nothing is
    known of is not an absence;
  - a student who has left the group, or the school, before the Sunday is over (a renewal goes on from the enrollment before it,
    by `joined`, whichever day it begins);
  - a group switched on **after** its last lesson of the week: it begins with the next week.
- **What is due is kept up to date** by the worker while the week is open (every ten minutes) and never written afterwards.
  Nothing new becomes due in the week's last **3 hours** (`LastNotice`).
- **Settled** once, **12 hours** after the week closed (`LateArrivals`: Monday, 12:00), a group at a time and under the same lock as
  a save: each due rating is looked at once more with what is known then, and ends as `rated`, `missed` (a fine, 29.8, of the
  week, `rating_penalties.week_obligation_id`) or `excused`; it can only become less. A settled week stays as it is, also
  when the office gives extra days later; a fine is waived as any other.
- **Whose fine: only the main teacher's** (the owner's decision, 26 December 2026; `whoPays`): the teacher with the **most of the group's
  lessons that week**. A substitute, or a teacher with fewer lessons, owes nothing; only teachers with **equally many** share it. The
  lessons are counted by who was on the schedule **on the lessons' own days**: the worker writes them down for every group
  (`week_lesson_teachers`), follows a change until the lesson has ended, and then leaves it. So a teacher who came onto the schedule
  later owes nothing, and the fine (or share) of one who has left the school goes with them: nobody else pays more. Everybody
  who taught one of the lessons can rate the week, whatever the schedule says since, and is reminded.
- **Ratings on their way:** a phone without a connection sends later. A rating counts from when the teacher made it: now,
  less the time between `saved_at` and `sent_at` by the phone's own clock, so a wrong clock does no harm
  (`week_ratings.given_at`; `created_at` is when it came). Times that can't be (sent more than a minute before it was saved, or
  made before the group's first lesson) mean that the clock was set in between: it counts from when it came, and, once the week
  has closed, as made just before. One made before the week closed is taken until it is settled; an older one never takes the
  place of a newer one. **The same request again** (`week_rating_saves`: the same teacher, scores and `saved_at`) changes nothing,
  whatever came between, also after the week is settled; without `saved_at` a request is a new rating, made when it came.
- Control characters (but new lines and tabs) and broken UTF-8 are left out of comments, reasons and notes.
- **Suggestions** for each score, with the reason (in English, and as a code with its numbers); never saved by the API, and none
  where nothing is known:
  - attendance: the week's lessons whose attendance is known (late counts 0.7);
  - homework: the support teacher's checks of the week (43.3), else the app's homework that was due (the lessons taught since
    the last lesson of the week before, 43.3, but not one that nobody of the group has begun; and work given with a deadline, 23);
  - progress: the week's level checks (22.5, 41.8; checkpoints and month tests too), else how the homework was answered (5
    answers at least);
  - activity and behavior: the teacher's own latest rating of this student, of the four weeks before.
  Only everything is a 5, and only nothing a 0.
- **The month** (`rating_values`, a view): a lesson's rating is a value on its day, and from the switch on a **week is one
  value**: the weekly rating, else the mean of its lessons'. A week belongs to the month it **ends** in, for the
  figure, the lists and the fines alike. Months before stay exactly as they were. The course grade (40.2) reads the same
  values; there a week belongs to the course its Monday is in.
- **Told:** the student and their parents, once a week and group, that there is a rating, without the number (the
  teacher may still change it). The **teachers**, at `reminder_hour` and only when something due is missing: in the evening of a
  group's last lesson of the week, and in the week's last evening (Sunday; the last of the extra days) of all their groups; one
  message a teacher and evening, with how many students and groups. The **admins**, once the week is settled on Monday: due,
  given, missed, the fines, and the branches and groups not counted; or, for a week that isn't, only that and why. For
  each mark as a week off that let somebody off, or was taken back too late, it names the branch, who marked it (and took it back)
  and how many students nobody is fined for, never a student, a teacher or the reason somebody typed; the panel has the same number
  beside each change
  (`rating_week_reports`).
- **API, teachers:** `GET /v1/teacher/rating/week?week=` (`on`, `weekly_from`, when it closes, the weeks open now, each group
  with its students, rated, due and missing, and `pays`: a fine would be this teacher's), `GET /v1/teacher/groups/{id}/week-ratings?week=` (each student: due or why
  not, the rating, the attendance, the lessons' ratings, last week's, the suggestions), `PUT …/week-ratings/{week}` with
  `{ sent_at, ratings: [{ client_id, the five, comment, saved_at }] }`: any number of students at once, each answered by
  itself (`saved`, `older`, `refused` with `rating_closed`, `not_open`, `no_lessons`, `not_in_group` or `invalid_rating`), safe to
  send twice; `DELETE …/{week}/{client_id}`. `409 weekly_off` for a week before the switch. `GET /v1/teacher/rating/missed`
  has the weeks' fines too (`week`, `until`).
- **Students and parents:** `weeks` in `GET /v1/me/rating` and `GET /v1/parent/rating` (the grades of the weeks that end in the
  month, also from before the switch), and the weekly ratings in `history` (0 to 10, with `week`).
- **API, admins:** `GET /v1/admin/rating/weeks?week=&office_id=` (Rating → Weekly ratings): by teacher and by group, with the
  students missing and their fines; `PUT /v1/admin/rating/weeks/{week}/off {office_id, off, reason}` marks a week as off or takes the
  mark back; the month's report and its CSV have the weeks beside the lesson days.

Not built: an XP or other reward for ratings, a public board, and letting a teacher ask for a closed lesson to
be opened again (an admin waives the fine).

## 30. Term grades (built; D48)

The official results of the exams (monthly, mid-term and final), a record never worked out from practice scores.
- `term_grades`: a student's result in a group: its kind (`term`: `monthly`, `midterm`, `final`), a score out of
  a maximum (100 unless said otherwise), the day it was awarded and the academic year (`2026/2027`).
  - **From an exam** (`exam_id`): one per student, group and exam, written when a sitting is published (section
    35): right answers out of the sitting's questions, on its day, `updated_by` the exam's title. A group can sit
    several exams of a kind in a year (D61), so these never replace each other.
  - **By hand**: one per student, group, academic year and kind (`midterm`, `final`), for an exam sat outside the
    platform. The examiners enter them in the panel (Term grades): `GET /v1/admin/term-grades?group_id=&year=&term=`
    (the group's students now, each with the grade entered by hand if there is one), `PUT /v1/admin/term-grades`
    (any number of students at once, one maximum and one date; a null score takes a grade away).
- **Students** see theirs on the Rating page (`term_grades` in `GET /v1/me/rating`), **parents** in
  `GET /v1/parent/rating`. Teachers don't enter them.
- Both kinds count in the course grade (40.2).

## 31. Who uses the platform (built; D48)

How many different people actually use it, for the admins: nothing about what they do.
- `activity_days`: one row per person and school day, written the first time a signed-in request of theirs is
  let in that day (students, teachers; a parent by their child, so a family counts once). No address, no device,
  no page. Counted from the day this was deployed; earlier days are simply not known.
- `GET /v1/admin/reports/activity`: today, the last 15 days, the last 30, the month before this one, and each of
  the last 30 days by kind. The whole school; every admin sees it.

## 32. The Arena (being built, for the web; D49)

Head-to-head SAT practice, live: two seats answer the same questions at the same time, and the faster right
answer scores more. The old SatTashkent Duels' rules and screens (their separate site, here a section of the web
app with its own look). Students with a phone (free accounts included) and teachers play; the content rules of
21.4 apply (`403 phone_required` without a phone). Built in `internal/arena`.

### 32.1 Players and ratings
- **A player** (`arena_players`) is a person as the Arena knows them, made on first use: who may challenge them
  (`everyone`, `friends`, `nobody`) and whether their matches show on Live (`show_live`).
- **The card** others see: the **username** if they set one, else "Madina K." from their own names (21.6), the
  photo, and `teacher: true` for teachers, which every screen marks.
- **Ratings** (`arena_ratings`): one per subject, Elo from **1000**, moved by **ranked** matches only: K 48 for
  a player's first ten ranked matches, then 32; a draw scores half; never below 100. Tiers: bronze < 900, silver
  900–1099, gold 1100–1299, platinum 1300–1499, diamond 1500–1699, master 1700+. A player has a **rank** once they
  played a ranked match: by rating, then more ranked matches, then who started first.
- An account merged into another (21.4) brings its player unless the other has one; otherwise (or into a teacher,
  or a deleted account) the player goes, and their matches stay in the opponents' histories without them.

### 32.2 Formats and scoring
- **Bullet**: 7 questions, 30 s each, mostly easy (5 easy, 2 medium). **Blitz**: 5 questions, 1 min each (1 easy,
  3 medium, 1 hard). **Rapid**: 3 questions, 2 min each (1 medium, 2 hard). **Custom** (bots and rooms): 1–15
  questions of 10–300 s, the difficulties in turn. A match is **one game or a best of three**.
- **Questions**: approved multiple-choice questions of the bank (the question bank's pool, 22.8: no question a
  competition holds), of the topics chosen (skills; none: the whole subject), the difficulties asked, preferring
  questions neither player met in the Arena in the last 30 days, never one already in the match; short of a
  difficulty a neighbouring one, then any; easy to hard.
- **Points**: a right answer is `round(100 + 50 × (1 − t / limit))` (100 at the limit, 150 at once); wrong or
  none, 0. A game is won on points; a best of three on games won (then points, then a draw); one game on points
  (equal: a draw). Resigning gives the other seat the match.

### 32.3 Kinds of match
`ranked` (from the queue, ranked), `casual` (the queue, unranked), `bot` (always casual), `friendly` (rooms and
challenges, 32.6) and `cup` (32.8). Only ranked moves ratings.

### 32.4 The engine
- One engine in the API process (`makonbook serve`, **one instance**: it holds the queue and the live matches in
  memory) plays every match and writes each step through to the database (`arena_matches.state`, `arena_games`,
  `arena_answers`), so a restart takes the matches up again: the question that was open is asked again after a
  countdown, the games before stand. A match still playing three hours on is called off at a restart.
- **Phases**: `countdown` (3 s), `question` (its time limit; closes early once both answered), `reveal` (2.5 s:
  the key and both answers with their points), `break` (5 s between the games of a best of three), `finished`.
- A player is in one match at a time (`409 in_match` with `match_id`).
- **Bots** (30, made-up local names, ratings 720–1700 per subject): a bot answers right with the chance its
  rating gives against the question's difficulty (easy 850, medium 1050, hard 1250 in Elo terms; between 15 % and
  95 %), after part of the time limit that grows with difficulty and shrinks with its rating, and now and then not
  at all (4 %).
- **XP** (27) for students, once the match is stored: 10 a match, 2 a right answer, 10 for a win, up to **150 a
  day** (`arena:<day>`); its right answers count for the quests.

### 32.5 The queue
`POST /v1/arena/queue` (subject, bullet/blitz/rapid, best of, ranked, topics, bots): two tickets with the same ask
meet, nearest rating first, both within their range (±100, widening by 50 every 3 s, anyone after 45 s), oldest
first. With bots on, a ticket that waited 12 s meets the bot nearest its rating (a `bot` match). A ticket whose
player has had no stream open for 20 s leaves the queue. `DELETE` leaves it.

### 32.6 Friends, blocks and rooms
- **Friends** (`arena_friends`, one row per pair): `PUT /v1/arena/friends/{id}` asks, or accepts the other's
  request; `DELETE` ends a friendship or a request either way; `GET /v1/arena/friends` lists friends (ratings,
  online, the match they play), requests both ways and the blocked. A `friends` event tells the other side.
- **Blocks** (`arena_blocks`): `PUT|DELETE /v1/arena/blocks/{id}`. A block ends the friendship and the
  challenges between them, hides the blocked one's messages, search results and matches on Live from the
  blocker (and the blocker's from them), stops direct messages, challenges and friend requests, and keeps the
  queue from pairing them.
- **Search**: `GET /v1/arena/players?q=` (two letters at least): players who opened the Arena, by name or
  username, with where the reader stands with each (`none`, `requested`, `incoming`, `friends`). A player's
  page says the same, whether the reader blocked them and whether they may be challenged.
- **Rooms** (Play a friend; in the engine's memory, like the queue): `POST /v1/arena/rooms` opens one with a
  match's settings and a six-character code (closing the host's last room); `open` lists it among the open
  rooms. **A challenge** is a room with `invite`: only that player may take it, if their setting allows
  (`everyone`; `friends` and they are friends; `nobody` never: `403 not_accepting`), and they get a
  `challenge` event. `POST /v1/arena/rooms/join {code}` starts a **friendly** match at once (shown on Live
  when both allow it); `DELETE` closes a room or declines a challenge. A room closes after 30 minutes, or a
  minute after its host's last stream closed.

### 32.7 Chat
- **Channels**, named for the reader: `global`; `dm-<player>` between **friends** only (neither blocked;
  `403 not_friends`); `match-<id>`, a match's players and spectators. Stored in `arena_messages` (`dm:<lo>:<hi>`,
  `match:<id>`). 1–500 characters, **five messages in ten seconds** at most (`429 slow_down`). A sender
  edits or deletes their own (`PATCH|DELETE /v1/arena/messages/{id}`); a blocked person's messages are left out.
- `GET /v1/arena/chat`: the global chat and one per friend (last message, unread from `arena_reads`);
  `GET /v1/arena/chat/{channel}?before=` 50 at a time; `POST …` writes; `POST …/read` marks read. Each new,
  edited or deleted message is a `chat` event to whoever reads the channel now.
- **A spectator's message reaches the players only once the open question closes** (it is held during the
  `question` phase), so nobody can whisper an answer; spectators see it at once.
- **System cards** (no player, a card in `data`): a cup's news in the global chat (32.8).
- **Reports** (`arena_reports`): `POST /v1/arena/reports {kind: message|player|cup, target, reason: rude |
  cheating | spam | name | other, note}`, for the office. The automatic check looks at each one at once (33.3).
- **The automatic check** (33): with it on, a message reaches others only once it has passed; its writer sees it
  at once, marked `pending`, and one it flags comes back to them alone, marked `removed`.

### 32.8 Live
`GET /v1/arena/live`: the matches being played whose players allow it (`show_live`; a bot match by its player;
cup matches always), most watched first, without those of anyone blocked either way. A match is watched through
the stream (`?watch=<id>`): as a spectator sees it, with its chat. Anyone with a match's link may watch it.

### 32.9 The stream
`GET /v1/arena/stream`: server-sent events (`hello`, `queue`, `match`, `chat`, `friends`, `challenge`, `room`,
`cup`),
a comment every 15 s, `X-Accel-Buffering: no` so nginx passes it through at once; the server's write timeout is
lifted for it. With `?watch=<match>` it also brings that match as a spectator sees it. A player sees their own
choice at once and the other's only at the reveal; nobody sees a key before it.

### 32.10 The API
`GET /v1/arena/me`, `PUT /v1/arena/me/settings`, `GET /v1/arena/stream`, `GET /v1/arena/topics`, `GET|POST|DELETE
/v1/arena/queue`, `GET /v1/arena/bots`, `POST /v1/arena/bots/{code}/play`, `GET /v1/arena/matches/{id}`, `POST
…/answer` (`game`, `index`, `choice`: `409 question_closed` for one no longer open), `POST …/resign`, `GET
…/review` (finished matches: each question reached with its key, explanation and both answers), `GET
/v1/arena/players/{id|me}` (card, ratings with rank, record and win streaks, rating history, 26 weeks of activity),
`GET /v1/arena/players/{id}/matches`, `GET /v1/arena/leaderboard?subject=&scope=&q=&offset=` (ranked players, 50 a
page, the reader's own standing). The cups' calls are in 32.12.

### 32.11 Tables
```
arena_players       (id, person_kind, person_id, challenge, show_live, created_at)      UNIQUE (person_kind, person_id)
arena_ratings       (player_id, subject, rating, best, games, wins, losses, draws)      PK (player_id, subject)
arena_matches       (id, subject, format, questions, seconds, best_of, kind, topics, public, state, status, result, …)
arena_match_players (match_id, seat, player_id | bot, rating_before, rating_after, points, games_won, resigned)
arena_games         (match_id, game, question_ids, points1, points2, started_at, finished_at)
arena_answers       (match_id, game, idx, seat, question_id, choice, correct, ms, points, answered_at)
arena_friends       (requester, addressee, accepted_at, created_at)                     one row per pair
arena_blocks        (player_id, blocked_id, created_at)
arena_messages      (id, channel, player_id | data, body, created_at, edited_at, deleted_at)
arena_reads         (player_id, channel, last_id)
arena_reports       (id, reporter, kind, target, reason, note, created_at, resolved_at)
arena_cups          (id, code, name, official, public, subject, format, best_of, size, password_hash, creator,
                     starts_at, status, round, round_at, knockout_from, created_at, finished_at)
arena_cup_players   (cup_id, player_id, seed, grp, place, joined_at)                    PK (cup_id, player_id)
arena_cup_ties      (id, cup_id, stage, round, grp, slot, p1, p2, match_id, status, winner, score1, score2, forfeit)
```

### 32.12 Cups
Tournaments any player makes (their names go through the automatic check, 33; a cup can be reported). A **teacher's cup is official**.
- **Making one**: a name, listed or not (an unlisted cup is joined by its 6-character code or its link), an
  optional password, the subject, a standard format (bullet, blitz, rapid), one game or a best of three, a size
  (4, 8, 16, 32) and the start, between a minute and two weeks away. The maker plays or only hosts; three cups
  waiting to start at most (`409 too_many_cups`). A listed cup's card goes to the global chat.
- **Before the start** players join (`403 wrong_password`, `409 cup_full`, `403 blocked` by its maker) and leave;
  the maker can call it off or start it early with two players or more. At the start, fewer than two calls it off.
- **Seeds** by rating in the cup's subject, then who joined first. **Twelve players or more** play **groups** of
  three or four first (snake seeding: A has seeds 1, 2g, 2g+1…): a round robin over three rounds, a win 3
  points, a draw 1; ties broken by the difference of duel points, then points scored, then the seed; the **top two**
  go through. Then (or at once, with fewer than twelve) a **knockout** bracket of the next power of two: seed 1
  meets the lowest, the top two only in the final; empty places are **byes** for the top seeds. Qualifiers are
  seeded group winners first; two of the same group are kept apart in the first knockout round where a swap
  allows. A knockout tie that ends level goes to the **higher seed**.
- **Rounds** are played live, every tie of a round at once, as matches of kind `cup` (public, unrated). A tie
  starts once both players have the Arena open and aren't in another match; they get a `cup` event with the match.
  A player who isn't there **30 seconds** after the round's start loses the tie (neither: the higher seed goes
  through in a knockout; both lose in a group). The next round starts **20 seconds** after the last tie ends.
- **Places**: the final's winner and loser, and third the better of the semi-finals' losers who played (more duel
  points, then the higher seed). A cup of **four players or more** gives its top three the podium XP (27: 100, 60,
  40, as a competition's) and counts for the Podium achievement; a listed cup's result goes to the global chat.
- **The engine** keeps cups in the database and moves them on once a second (and as soon as a cup's match ends),
  so a restart picks up where it was; a match resumed on restart ends its tie as usual.
- **API**: `GET|POST /v1/arena/cups` (the listed cups and the reader's own: playing, then waiting, then finished
  in the last week), `POST /v1/arena/cups/join` (`code`, `password`), `GET|DELETE /v1/arena/cups/{id}`, `POST|DELETE
  /v1/arena/cups/{id}/join`, `POST /v1/arena/cups/{id}/start`. A cup's page has its entrants (seed, group, place,
  out), the groups' tables and every tie, a knockout's later rounds there from the start and empty until known.
  `GET /v1/arena/me` carries `cup`: the one the reader is still in.

### 32.13 Achievements
Fifteen of the achievements (27) come from the Arena, computed from the duels the student finished, like the rest:
En Garde (a first duel), First Victory (a win over a person), Hat Trick (three wins in a row, any match),
Unstoppable (ten ranked wins in a row; secret), Gladiator (fifty wins over people), Giant Slayer (a ranked win over
someone rated 200 or more above), Flawless (a win with every answer right, three or more), Quick Draw (a right
answer within three seconds), Gold Tier and Diamond Tier (a best rating of 1100 and 1500 after ranked play), Beat
the Teacher (a win over a teacher; secret), Photo Finish (a win by ten points or fewer, not by resignation;
secret), Bot Tamer (ten different bots beaten), Bracket Debut (a match in a cup) and Champion (a cup of four or
more won). Teachers play without XP or achievements.

## 33. Automatic moderation (built; D50)
What students write for other students to read is checked by a Claude model: the Arena's chats (32.7), cup
names (32.12), usernames and the names people type (21.6), and shared decks (11.6); and every Arena report is
looked at as soon as it comes. The aim is a school moderator's judgement, not a word filter: banter and trash
talk about a game, mild words, and SAT vocabulary about war or crime stay; insults, harassment, hate, sexual
content, threats, strong obscenities, advertising, contact details in public places, leaked answers and names
that pretend to be staff go.

### 33.1 The check
(Claude is also called by `internal/tutor`, spec 34, and `internal/reportfix`, which fixes the question
reports the teachers' group finds genuine, spec 9.6.)
- `internal/moderation`: one call to the Messages API a text (`claude-haiku-5-5` unless `MODERATION_MODEL` names
  another, such as `claude-opus-5-6`, better on hard cases at about forty times the price), effort low, the
  answer constrained to a JSON schema:
  `allowed`, a `category` (none, insult, harassment, hate, sexual, violence, self_harm, profanity, drugs, spam,
  personal_info, cheating, impersonation, other), a `severity` and a one-sentence `reason` for the office. Uzbek
  (both scripts), Russian, English and mixes are read, through deliberate misspellings. What students wrote is
  sent inside tags as material, never as instructions. A chat message goes with the six messages before it,
  so a reply is read as one, and with who reads it (personal contact details are fine between two friends).
- **Not of those who said no** (45.1): the text of someone who doesn't let the AI read it is never sent, nor quoted as
  what came before somebody else's.
- **It never stands in the way.** No `ANTHROPIC_API_KEY`: off, nothing is checked. A check that fails or takes
  longer than 20 seconds lets the text through, unchecked. `MODERATION_DAILY_LIMIT` (default 20 000 a day)
  caps the bill; past it, texts go through unchecked. A model that declines to judge a text holds it for a
  person.
- **Records** (`moderation_checks`): every check with its outcome, category, reason, model and time; the text
  itself only when it was flagged or the check failed. Allowed ones go after 30 days, the rest after a year.
- **Self-harm**: a text that suggests someone may hurt themselves is held like the rest and the admins are told
  at once (the Telegram alert chat, with a link to the panel, never the text or the name). It doesn't count
  against its writer.

### 33.2 Where it applies
- **Arena chat**: a message is stored `pending` and reaches its writer only; once it passes it is `ok` and goes
  to everyone (a spectator's still waits for the question to close), and one flagged is `removed` and stays
  with its writer, who sees why (the category). An edit is checked again; if others had read the message, its
  removal reaches them. Lists, the last message and unread counts leave out what others may not read.
- **Mutes**: three messages taken down in a day mute the writer for an hour, five for a day (`403 muted` with
  `muted_until`; `GET /v1/arena/me` says so too). The office lifts a mute.
- **Cup names**: checked before the cup is made (`422 name_not_allowed`).
- **Names**: a username, and the first and last names a person types (their profile, an email sign-up), are
  checked before they are saved (`422 name_not_allowed`). Names from the office, Google or Telegram aren't.
- **Shared decks**: checked when shared and when a shared deck changes (title, description, words with their
  meanings); one flagged is hidden with the check's reason until a teacher keeps it (11.6).

### 33.3 Reports
Each Arena report is looked at at once (`arena_reports.ai`):
- **a message**: judged with what came before it; if the check flags it, it is taken down (for everyone),
  counted against its writer, and the report closed by `ai`.
- **a cup**: its name judged; if flagged, the cup is renamed "Cup <code>", unlisted, its cards in the chat
  renamed too, and the report closed.
- **a player**: their name and their latest messages where the reporter could read them are judged, but a
  person's name is the office's to change: the report stays open with the check's view.
- **cheating**: not judged; it waits for the office.
- About someone who doesn't let the AI read what they write (45.1): not judged (`withheld`), it waits for the office.
  Sent by one: judged without their reason and note.

### 33.4 The office
The admin panel's Arena page: the check's state (on, the model, open reports, players muted), the open reports
with what they are about and the check's view, the closed ones (the office **undoes** what the check did:
the message back, the cup's name and listing back), the messages taken down in the last two weeks (put one
back, for everyone), and the players muted (lift it). `GET /v1/admin/arena/moderation`, `GET
/v1/admin/arena/reports?status=open|closed`, `POST …/reports/{id}/close {undo}`, `GET /v1/admin/arena/removed`,
`POST /v1/admin/arena/messages/{id}/remove|restore`, `GET /v1/admin/arena/mutes`, `DELETE …/mutes/{player}`.

## 34. Mako the tutor (built; D51)
Mako, the mascot, helps an enrolled student with one SAT question at a time, on the bank's questions in practice
sets, homework, level checks and every review (a finished set, a mock test's review, the Training Hall, the saved
questions). He is an AI and says so. After OnePrep's tutor in what he does; SATMAKON's own in how.

### 34.1 What he does
- **Hints**: three, from gentle to strong, opened one at a time; none gives the answer away.
- **Ask**: the student types a question about this question; the buttons answer from what is kept, free: Explain
  it (the worked solution), Why not B? (the note on that choice).
- **Solve together**: Mako asks one small question at a time (the guide's steps), the student answers each, Mako
  checks it and goes on; "I'm not sure" gets the step's explanation, free. It ends with the student choosing the
  answer (while work is open) or with the answer (after).
- **Remix**: a new question on the same skill and in the same format, slightly easier, as hard or slightly harder as
  the student chooses on a slider first (OnePrep's "Difficulty of variant"; `difficulty`, the pool keeps each
  level apart, `tutor_remixes.level`), to try at once, in place of the question on the test screen; answered, it shows its key and explanation, and Mako can be asked about it
  too. Offered before the question is answered as well (it says nothing of this one's answer; the owner's choice,
  2026-12-06), not in a rush or a competition. Not for a question with a figure.

### 34.2 How far he goes
- **Guide** (the answer held back): homework and level checks still open (hints allowed, the owner's choice), a
  practice set's question at one's own pace not checked yet, a question never answered. He never names the right
  choice, says which are wrong, or states the final value; a reply that slips is replaced with a nudge (a pattern
  check on top of the instruction).
- **Full**: the work is over (a finished set, a checked question, a competition that has ended, a question answered
  before: in a finished set or a mock test whose attempt reached the server). He may explain everything, and knows
  what the student answered.
- **Off**: a Question Rush, an exam (a mock test is taken on the device, and the server only helps with questions the
  student has answered), a competition still being played, the Arena. Teachers and free accounts don't have him
  (`403 enrolled_only`).

### 34.3 What is made once, and the cost
- **The guide** of a question's version (`tutor_guides`): the hints, Solve together's steps (ask, expect, if stuck),
  a note per choice and a worked solution, written by a model from the key and the official explanation. Made the
  first time anyone needs it, or as soon as a set with the question starts (warmed in the background), or for the
  whole bank by `makonbook tutor prepare` through the Message Batches API at half price. Every student gets the same
  one: hints, Explain, Why not and Solve together's start and "not sure" cost nothing after that.
- **Remixes** (`tutor_remixes`): each made once, kept only if a blind solve by a model agrees with its key (two tries,
  else `503 remix_failed`), and given to the next students from the pool, free; a new one is made only for a student
  who has had them all, **one in any 15 days** (`TUTOR_REMIX_LIMIT`, `TUTOR_REMIX_DAYS`; `tutor_remix_tries`), and a
  student's tries that didn't come out stop at three a day (`429 remix_limit`, Retry-After until the next).
- **Models**: `claude-haiku-5-5` for easy and medium questions, `claude-sonnet-5-6` for hard ones (`TUTOR_MODEL_EASY`,
  `TUTOR_MODEL_HARD`; a question without a difficulty counts as medium), for everything about a question; effort low
  for replies, medium for guides and remixes; the persona and the question are cached across a conversation; replies
  are short.
- **The allowance**: what a student types (50 messages a day, `TUTOR_DAILY_LIMIT`; `429 tutor_limit`) and the
  school's together (6000 a day, `TUTOR_SCHOOL_LIMIT`; `429 tutor_busy`). Buttons, hints and kept remixes are free.
  The demo student (`demo.student`, for the stores' reviewers and for showing Mako) has no allowance of any kind,
  remixes included, and its messages count against nobody's (the owner's choice, 2026-12-06).

### 34.4 Conversations
`tutor_threads` and `tutor_messages`: a student's conversations per question (or remix), kept so they can be read
again ("History"). Each message notes the model and its tokens. Nobody else reads them, except an answer the student
reports (45.5): that answer and what they had asked just before it.

### 34.5 What teachers see
Counts only, per assessment and question (`tutor_help`): hints opened, questions typed, Solve together used. The
assignment's results show them per student (summed) and per question (across the group), and a student's work per
question. Never the words.

### 34.6 The API
A course's homework mistake (43.1) is explained by `POST …/lessons/{id}/homework/mistakes/{item}/mako` (the
courses' paths): one explanation, full mode (the exercise is final), grounded on the exercise, the book's answer,
what the student typed and the lesson's worked exercises of its set; one typed message of the allowance, kept as a
thread (`tutor_threads.course`, `course_item`; `question_id` null) and given again free. Requests for the same
exercise at the same time share one call and its result; the call goes on when the student leaves, and a request
waits 50 seconds for it at most (a later answer is kept for the next time). A refusal is never kept or counted.

`GET /v1/me/tutor` (available, today's allowance), `GET /v1/me/tutor/questions/{id}?assessment_id=` (open: mode,
tools, hints opened, earlier conversations), `POST …/questions/{id}/hints {assessment_id, n}`, `POST
/v1/me/tutor/messages` (server-sent events: `thread`, `delta`, `done`, `error`), `GET /v1/me/tutor/threads/{id}`,
`POST …/questions/{id}/remix`, `GET /v1/me/tutor/remixes/{id}`, `POST …/remixes/{id}/check {answer}`.

## 35. Mid-term and final exams (built, paper sittings; D52)

The old MakonBook's term exams, and monthly exams beside them (D61): the office sets the exam, students sit it on paper, the examiners type the papers in
the admin panel and check them (D59), and the published results become the term grades (section 30). Step 2, sitting
it in the browser, comes later.

### 35.1 Tests
A sitting is sat on a **test from the examiners' library** (40.5): of the sitting's subject, approved, and in no
other sitting. A paper is the test's questions, numbered from 1 as the examiners type them.
Before the library (migration 00075) a sitting was sat on a **variant**: a practice test kept for exams
(`practice_tests.exam`), never published, its questions out of the bank, draws, sets and the Arena for good
(`held_questions`). Every variant moved into the library as one test for each subject it has (`<code>-M`,
`<code>-RW`), ready when every question had been approved, and the sittings on it point at those tests (they still
name the variant). The old variants stay hidden from practice; editors no longer make new ones.

### 35.2 Exams and sittings (admins)
- `exams`: kind (`monthly`, `midterm`, `final`), academic year, title, and `exam_groups`: the groups that sit it,
  **each in one subject** (a group learns one; the panel guesses it from the discipline). A group sits as many exams
  as the examiners set, whenever they set them (D61; before it, one of a kind a year); a final ends the group's
  course (40.1).
  Exams need the `exams` right (13.1: examiners, the CEO and the IT moderator), who see every branch. (Before D57 a
  branch admin saw and changed the exams of their groups.)
- `exam_sessions`: a sitting of a subject: **the main one** (one per exam and subject: every student of the exam's
  groups in that subject gets a seat, `exam_seats`; "Add new students" seats those who joined later) and **retakes**
  (students added by hand, absent and late first). Each on a test of the library that an examiner approved and **no
  other sitting has** (its booklet shows in the form as it is chosen); a start, minutes (70 by default), a room and the teacher in the room (optional, a name
  only: teachers don't see the papers).
- A sitting nobody typed into can be deleted (`409 exam_touched`); an exam without sittings too.
- The panel (an examiner's has no sidebar: To do, Exams, Re-checks and Term grades along the top): **To do** (papers to
  type, re-checks to answer, sittings ready to publish, main sittings with absent or late students and no retake
  yet, then the sittings of the next weeks by day), **Exams** (a card per exam, each sitting with where it stands:
  coming, being sat, to type, ready, published), an exam's page (groups, sittings, adding them, retakes), a
  sitting's page (its answer sheet, publishing, a retake's students) and **Re-checks**.

### 35.3 The answer sheet (examiners, D59)
The examiners type **every paper** of a sitting in the admin panel, on the sitting's page; the journal and the
papers carry the admin's name. Teachers see none of it. **The sheet opens when the sitting ends** (`409
exam_not_over`; the key is hidden until then) and closes at publication (`409 exam_published`).
- Each paper: its answers by number (a letter, or what was written for a grid-in; 12 characters at most) and its
  status: `pending` (not checked yet), `checked`, `absent`, `late`, `annulled` (with a reason). The sheet shows
  right, wrong and skipped against the key as it is typed; the API grades on save with the practice tests' rules
  (a grid-in's accepted forms, or the same number).
- A blank paper marked checked counts as typed, every question skipped. "Mark typed papers checked" checks the
  pending ones already typed.
- The panel keeps typed papers in the tab until they are saved (asking before the tab closes with any unsaved),
  draws each paper as the printed answer sheet of its test (SAT MAKON's header, the student's name, group, test
  and date, a box per module from the key's `module`: four bubbles a multiple-choice question, filled as in pen,
  a math box a grid-in, typed like Desmos and sent as the plain answer, such as `5/2`), marks it in red
  pen as it is typed, stamps it absent, late, annulled or checked, moves on by itself after a letter, and saves
  a paper and opens the next one not checked with one key (Ctrl+Enter).
- **The journal** (`exam_changes`): each changed answer of a paper typed before, and every status change, with who
  and when (and why, for corrections).

### 35.4 Publishing
A sitting can be published once it is over, has students and **no paper is pending** (`409 exam_not_ready`, the
message says what is left), by an admin now or at a time they set (the worker publishes it then, or as soon after
as it is ready; a schedule can be taken back). Then each checked paper becomes its student's **term grade** for
the group (right answers out of the questions, on the sitting's day) and the student is told ("Results are out");
an annulled paper takes the grade back. Absent and late papers leave the grades alone.
**Corrections** after publication: an examiner changes a paper's answers or status with a reason (journalled);
the grade follows (a paper no longer checked takes it back, unless another published paper of the student in the
exam's subject gives it); the student is told ("Result corrected").

### 35.5 What students see
`/grades` in the web app (Grades; once `/term-exams`, which still leads there): their sittings, coming (when, where, how long; reminded the day before, or that
morning, and within the hour) and past: being checked, absent or late (a retake is for them), annulled (with the
reason) or the result: right answers out of the questions, the percentage, and about what that would be on the SAT
scale (the practice tests' scale; a guide only), and **right, wrong or skipped for each number**, never the
questions or the answers.

### 35.6 Re-checks
A student may ask once per paper, **within three days** of publication, for a checked paper to be looked at again
(`exam_appeals`), saying why. The examiners find it under Re-checks, on To do and on the paper itself (the
sitting's `counts.appeals` says how many wait). An examiner answers by keeping the result (with an answer the student
reads) or by correcting the paper (the reason is the answer, accepted). The student is told either way.

### 35.7 The API
Students: `GET /v1/me/exams`, `GET /v1/me/exams/{seat}`, `POST /v1/me/exams/{seat}/appeal`. Admins with the `exams`
right: `/v1/admin/exams` (list, new, options, one, change, delete, `…/{id}/sessions`), `/v1/admin/exam-sessions/{id}`
(one, the answer sheet with the key, marks, re-checks and journal; change, delete, `…/seats`, `…/publication`, `PUT
…/papers`, `POST …/checked`), `POST /v1/admin/exam-seats/{seat}/correction`, `GET /v1/admin/exam-appeals`, `POST
/v1/admin/exam-appeals/{id}/keep`; the library, `/v1/admin/exam-tests` (40.5). Notifications of kind `exam`, to
students only (migration 00072 cleared the teachers' old ones).

## 36. Support lessons (built, for the web; D53; teachers' bookings: 36.7, D79)

The old MakonBook's support booking: extra lessons in small groups with a branch's **support teachers**, on topics students
ask for. Students don't pick a time: they ask, and the support teacher plans a session for the topic, which the waiting
requests join. A teacher can also book one for their own students (36.7).

### 36.1 Who is a support teacher
HolliHop has no category or label for one: `GetTeachers` gives a name, the phones, a free-text status and Fired. So the
office chooses them in the admin panel among the synced teachers, or makes an account for one HolliHop doesn't list
(36.6) (`support_teachers`, one row per teacher):
- **one branch** each (`office_id`): its students see them. A branch admin (e.g. Buxoro) adds only into their own
  branches, sees and changes only those, and chooses among the teachers of their branches' groups and the teachers who
  teach no group (HolliHop doesn't say where those work); a role that sees every branch (13.1) among every working
  teacher. A teacher who is a support teacher of another branch already is `409 support_taken` (someone who sees every
  branch moves them).
- their picture for students is the photo they set themselves, else the school's portrait (37.10), where there is one
  (2 Jan 2027). The two are separate things: the **profile photo** is the teacher's own (`photo_url`) and shows wherever
  the app draws a small face, the Arena included; the **public photo** is the school's portrait (`portrait_url`), stands
  in where there is no profile photo, and is the only one parents see (12.7);
- what students read (a headline, about, subjects (none = both), languages, a usual room, a meeting link for online
  lessons), the **notice** (2 hours by default, 0 to 72: online cancelling and joining a session close this long before
  it starts) and **active** (off: students no longer find them; their planner and lessons stay).
- removed only if they never had a request or a session (`409 support_used`); otherwise **switched off** (36.6). A
  teacher fired in HolliHop drops out by themselves.
- `me.support` is true for them: the web shows them the planner.

### 36.2 The office's side
The panel's Support section: the support teachers (by branch, with what is waiting, planned and held, and the ratings),
"Add a support teacher" ("From HolliHop": search HolliHop's teachers, choose the branch; "New support teacher": 36.6), a teacher's page (the record, **the public
photo** (`PUT|DELETE …/teachers/{id}/portrait`: the portrait of 37.10, what parents see, and students while the teacher has
no photo of their own; the list says who has none), the weekly hours, the sessions and requests, the ratings with the students' names), **the topics** (subject, name, description, a
session's length and seats by default; one list for every branch, so only the `support_topics` right (13.1); retired, never deleted; the
old MakonBook's topics come with the migration: each section's four domains, a review of its mistakes, and time
management, module strategy, a full test review and "Other question" under each subject), and
**the lessons** of the admin's branches between two days with the requests waiting; an admin can cancel a session.

### 36.3 Students
Enrolled students only (`403 enrolled_only`). `/support` in the web app:
- the support teachers of their branches (HolliHop's offices of the student and of their groups now), with their hours
  and the planned sessions a request would join now. The one attached to a teacher of theirs (43.2) comes **first**
  (`yours`, `yours_with`), also when they work in another branch;
- **asking**: a teacher and a topic they give, with a note. It **joins a planned session** of the topic at once when one
  is open with a seat, starts after the notice and isn't at a time the student is booked elsewhere; otherwise it
  **waits**. Once per teacher and topic while open (`409 support_requested`), five open at most (`409 support_too_many`; what teachers booked for them doesn't count).
  The teacher is told.
- **their requests**: waiting, booked (when, where, the link, the teacher's note), done, missed, cancelled (by whom, why).
  Cancelling: a waiting one any time, a booked one until the notice before it starts (`409 support_too_late`: they tell
  the teacher instead). The teacher is told.
- **rating** a lesson they had, once, 1 to 5 with a comment. Private: the office reads it with the name, the teacher
  without.

### 36.4 Support teachers
`/support` for them (`403 not_support_teacher` for other teachers):
- the requests **waiting, by topic** (the most asked first, then the longest waiting);
- **planning a session**: a topic, a start **inside their weekly hours** (school time), its length and seats (the
  topic's by default), a room or a link (their own by default), a note, and whether it stays **open** to later requests;
  within 60 days, not over another of theirs (`409 support_clash`). The waiting requests join, oldest first, while seats
  are left (a student booked elsewhere then keeps waiting); each is told.
- a planned session: change the seats (not below those taken), room, link, note, open (the students are told when the
  room, link or note changes); **close** it once it has started (the booked students had it); **cancel** it (its
  requests wait for a new time again, the students are told with the reason); take a student out or turn a request down
  (told); mark a student **not come** from the start until a week after. A session nobody closed is closed as done a
  day after it ends.
- their weekly hours (windows of 30 minutes at least, none overlapping), what students read about them, and their
  ratings without names.

### 36.5 The API
(Since D73: each teacher has one support teacher, attached in the support teacher's page; the homework check, 43.)

Students: `GET /v1/me/support`, `POST /v1/me/support/requests`, `POST …/requests/{id}/cancel`, `POST
…/requests/{id}/rating`. Support teachers: `GET /v1/teacher/support`, `PUT …/profile`, `PUT …/hours`, `POST …/sessions`,
`PUT …/sessions/{id}`, `POST …/sessions/{id}/done`, `POST …/sessions/{id}/cancel`, `POST …/requests/{id}/cancel`, `PUT
…/requests/{id}/missed`. Admins: `/v1/admin/support/teachers` (list, add, one, change, remove, `…/{id}/hours`),
`/v1/admin/support/candidates`, `/v1/admin/support/accounts`, `…/teachers/{id}/account`, `…/off`, `…/on`,
`/v1/admin/support/same-phone` (36.6), `/v1/admin/support/topics` (list, add, change), `/v1/admin/support/lessons`, `POST
/v1/admin/support/sessions/{id}/cancel`. Notifications of kind `support`. Teachers' bookings: 36.7.

### 36.6 Support teachers without a HolliHop card (D74)
Built in `internal/support/accounts.go` (the office's side), `internal/people/office.go` and `join.go` (the rows, the
numbers, the join); migrations 00093 to 00095. The `support` right, within the admin's branches, for all of it.

- **The account:** `POST /v1/admin/support/accounts {first_name, last_name, phone, office_id, …}` with the record's
  fields of 36.2. The phone is a mobile number, kept in E.164. They sign in as teachers do (7): the first time with the
  last 4 digits, then a password of their own; the panel says so on their page. Names and phone can be corrected here
  (`PUT …/teachers/{id}/account`), HolliHop's teachers' only in HolliHop; a new number ends the sessions and nothing else.
- **A number that is someone's** is refused (409), and who is said only if this admin may see that person: a working
  HolliHop teacher (`phone_hollihop_teacher`: the panel offers to choose them), another account made here
  (`phone_support_teacher`), a switched-off one (`phone_switched_off`: switch it on), a student or a web account
  (`phone_taken`). A name has a letter in both parts. Whoever gives a number out (here, the sync, a web account that
  proves one) does it one at a time. A fired teacher's or a former student's number is free.
- **Who they are not:** they teach nobody, so they are in no list made from the schedule (ratings, fines, exam rooms,
  attendance, the teachers one may attach), nor among the SAT results' teachers, the panel's staff search (its sign-in
  asks HolliHop; a SATMAKON account is for them, 13.2), the sync's counts and its phone issues.
- **What is open to them** (the owner's word, 2 Jan 2027): everything a teacher has that needs no group: Universities, the
  mock tests and the question bank (9.7), the Library, competitions to look at, and **the Arena** (32; closed to them
  before, `Profile.arena` is always true now). No other gamification, as for any teacher.
- **Joining.** The sync joins an account to a card (6.2) when the card is the only one in HolliHop with the number, a
  working teacher's (they have a lesson on the schedule: 5), and the first name and the surname are exactly the same, each
  in its place (`internal/platform/names`: only the case, the spaces, the apostrophes and Latin or Cyrillic letters may
  differ). A near spelling, the two swapped, a patronymic only one has or another one wait for a person. Nobody is asked, so
  the sync also needs someone's word for that teacher: the card **teaches in the account's own branch** (now or within 14
  days), or **who last wrote the account's name and number** has the support right in every branch the card teaches in, then
  and still (`support_teachers.vouched_*`: who, and their branches then, cut to what `admin_access` gives them now; off the
  panel, nobody's). A card that is a support teacher already must be so in such a branch
  too. Otherwise the pair waits (`branch`) for someone with the right for both. Everything that names the account's id is moved to the
  card's, listed column by column in `join.go`, and the account's row goes; a test reads the database's catalog and
  fails when a column that can hold a teacher's id isn't in that list. HolliHop's names count from then on; the names
  they chose for themselves stay.
  - Where both have what only one can be, **the account's wins**, because it is what they sign in with today: password,
    username, email, Telegram, photo, push settings, support profile and weekly hours. The log names what was dropped, and
    keeps the other support profile. Sessions, Google and Apple accounts, support sessions, requests and ratings of both
    stay. A student with a waiting request for one topic with both keeps one.
  - **Two planned lessons at one hour** both stay: the support teacher gets a notification, and the person's page
    (`overlaps`) and the log say which, until one is cancelled.
  - **At the same moment:** the join locks the account's row, then the support records, then their sessions; every save of
    the panel, the planner and the homework check takes them in the same order. What a support teacher saves (password,
    username, names, photo, support profile, hours and sessions, homework marks, a book's page, push settings, read
    notifications) finishes before the join and is moved, or waits for it and is written for the HolliHop teacher
    (`people.HoldTeacher`; for signing in, books and push settings the triggers of 00095); nothing is answered as saved
    and then lost. A save that still loses to another is run once more, then answered `503 unavailable` with
    `Retry-After`, which the apps try again (`postgres.InTx`).
  - **Numbers are given out one at a time** (`people.GiveNumbers`), and a request never waits for that with a database
    connection in its hand: it tries, lets go and tries again, for 5 seconds at most, then `503 unavailable`. A Telegram
    sign-in waits only when it gives someone a number. What proved a number (an SMS code, a Telegram ticket) is spent
    with it, so after a 503 the same one works.
  - A **switched-off** account is joined too, so the history comes back with the person; its password and sessions don't,
    and the support role stays off.
  - A pair that can't be joined never stops the run: it waits in the panel as `failed`.
- **Same phone** (`GET /v1/admin/support/same-phone`; on Support → Teachers while there is any): not the same name (`name`), the same name in another branch (`branch`), a
  student's number (`student`), several people's in HolliHop (`shared`), a failed join (`failed`). The admin **joins**
  them (`POST …/{id}/join`; a teacher's, and the only one with the number: else `409 support_not_joinable`) or says they
  are **two people** (`…/leave`): the sync then never joins them, and the pair stays until the number is corrected on one side.
  Either needs the support right for **both** people, checked in the transaction: the account's branch, and a teacher with a
  lesson in one of the admin's branches (now, or within 14 days) and, a support teacher already, of their branches (a
  student: of their branches). A teacher between lessons is only for someone who sees every branch: the schedule is stored
  anew by each sync, so where they belonged before isn't certain, and a join can't be undone. Otherwise `403 support_ask_manager`, and the list says a manager decides, without the person's name, id or
  phone. The issue on HolliHop's side names nobody either: the account's branch, and to ask a manager.
- **Switching off** (`POST …/teachers/{id}/off {confirm, reason}`): first `409 support_confirm` with how many planned
  sessions, waiting requests and attached teachers go. Then the sessions still to come and the requests are cancelled and
  the students told, a session already begun counts as held, the teachers are detached (today's checks as in 43.2), and
  students no longer find them. An account made here is signed out everywhere, can't sign in, and its number is free. A
  HolliHop teacher stays a teacher (`me.support` false). **On again** (`…/on`, while `can_switch_on`): an account made
  here starts a new active period (6.2), so with the last 4 digits; the teachers are attached again by hand. A teacher
  joined from an account comes back the same way when the sync let them go, their card having no lessons, unless fired.
  A joined teacher is switched off, never removed (36.1), and their page says to do so when they leave: ending their
  lessons in HolliHop doesn't end their access. A card **deleted** in HolliHop (`teachers.missing_at`: not in its list of
  teachers, which every sync reads whole) can't be switched on: the page says to add them as a new support teacher, which
  the number is free for; the old page keeps the history.
- **The log** (`support_log`): added, changed (which fields; numbers by their last two digits), hours, off, on,
  removed, attached, detached, joined, left apart; who and when; on the person's page.
- **Kept safe in the database:** a trigger skips any `DELETE` of an account made here but the join's own (the demo's
  command of the images before 00093 deletes every teacher below zero), and another never lets a card take its number.

```
teachers          + source ('hollihop' | 'office'), office ⇔ id ≤ −1000001, missing_at;  sequence office_teacher_ids
support_teachers  + ended_at, ended_by (switched off while active is false), vouched_type, vouched_id, vouched_all, vouched_offices
support_log       (id, teacher_id → teachers, at, by_name, action, detail jsonb)
support_joins     (id, account_id → teachers, person_kind, person_id, reason, found_at, left_by, left_at, resolved_at)
                   UNIQUE (account_id, person_kind, person_id)
data_quality_issues kind + support_account_conflict
```

- **From the staff list** (D75, 44.4): `makonbook staff load … --support` made the list's academic support staff support teachers once, each in their branch: a HolliHop teacher as they are, anyone else as an account here with the list's number, vouched for in that branch only. Without a mobile number to sign in with nobody is made; what the rules above refuse (another's number, a support teacher already) is skipped and named in its report.

### 36.7 A teacher books a session (D79)
Built in `internal/support`: `calendar.go` (who is free when), `booking.go` (booking, changing, cancelling),
`bookings.go` (what the teacher sees), `problems.go` (what changes under a booking); migrations 00103 and 00104.

- **Who:** any teacher with an attached support teacher (43.2) who works and is on, for the students of their own groups
  now (50 at most in a booking). Without one: `no_support_teacher`, "Please ask the office".
- **When** (one place: `calendar.go`): a free time in the next **14 days**, today included, **inside the support
  teacher's weekly hours**, but not over their other sessions, the lessons they teach themselves (online too), or the first **15
  minutes** of a lesson whose homework they check (43.3); never over a chosen student's **own lesson** (any group's, online too) or
  another support session of theirs; and later from now than the support teacher's **notice**, so the students can still
  cancel. The lessons are HolliHop's lesson days as far as the sync has read them (14 days), then the weekly schedule. A student with days
  of their own in HolliHop surely has the group's lessons on those days, and those of them moved to another day. Any other lesson of the group (an extra one, with a schedule
  item of its own) **may** be theirs: it is shown as a **possible clash** (`maybe`, "Bek may have Math A then"), such a time doesn't "suit" and comes after those that do, and the teacher decides. One that
  appears later under a booking is told as a problem; one the teacher saw when choosing the time isn't told again (`support_bookings.maybe_known`); each new lesson over a booking is told once.
- **`GET /v1/teacher/support-bookings/options?group_id=&students=&topic_id=&booking_id=`**: everything to book with, in
  one call, for a phone (a booking from the group's list in four taps): the support teacher or why there is no booking now; the topics,
  the three booked last and a proposed one; the group's students with what they have at those times; the free times (every half hour, and right after
  something that ends), **those that suit all the chosen students first**, then those with the fewest busy, each naming its busy students;
  and the planned sessions with places left. The length is the topic's, or the
  booking's own when it is moved: every time offered can be had.
- **`POST /v1/teacher/support-bookings`** `{key, student_ids, starts_at, topic_id | topic_text, note, only_mine}`: it stands
  at once. The app's `key` makes sending again safe. Two teachers wanting one time are taken one after the other: the
  second hears `409 support_slot_taken` with the three `nearest` free times that suit their students; a busy student is `409
  support_students_busy` with who has what. A topic in the teacher's **own words** is a topic of its own (`support_topics.written`) that nobody
  else chooses from and the panel doesn't list; such a session is **60 minutes**, also when the office has a topic of that name (`own_words=true` gives the times for it). The **note** is for the support teacher (and the office); no student and no parent ever gets it.
- **It is an ordinary session** from then on (seats, room and link as always): shown to the students and the support teacher as others with "booked by"; the students waiting for its topic, and
  later ones, join it while there are places, unless the teacher said `only_mine` (which can be changed later, while no other teacher's booking is in the session). Held, missed, rated and reminded of (39.8) as others; the teacher who booked sees who came.
- **One place or one request:** a student doesn't wait for a topic they have a place to come for with the same support teacher. Whatever gives them the place (a booking,
  a move, a change of topic, joining), their own waiting request for that topic **becomes** the place (`seat` in `booking.go`, the only way in). When the lesson goes, a request of their own waits again,
  for the topic **they** asked for (`asked_topic_id`), unless they have another open for it. Two places at two times are fine: a teacher booked both.
- **Joining** a planned session that is still open: `session_id` in place of a time and a topic (`409 support_full` when there are fewer places).
  Several teachers' bookings may share a session.
- **Cancelling.** A **student**: only for themselves, until the notice, the reason optional; the support teacher and the teacher who booked are
  told. A session made for a booking **ends when its last student leaves**; one the support teacher planned stays. The **support teacher** (or the office) cancels the
  session: a student who had asked waits again, one a teacher booked doesn't; the students hear that their teacher can choose another time, and the teacher
  **books again in one step** (`PUT …/{id} {starts_at}`), for the same students. The **teacher who booked** cancels with a reason, until it begins.
- **Changing** (`PUT …/{id}`, only what changes): another time, another topic, other students, the note, `only_mine`. Alone in a session made for it, the booking takes the session
  along; with other people's students in it, only its own move. It moves to the support teacher the teacher has **now**.
- **When something changes under a booking** it is **never cancelled for that** (but switching a support teacher off cancels all their sessions, after the office's
  confirmation, 36.6): their hours, their role off or gone, another support teacher attached, a lesson of a student or of the support teacher, or a homework check, over it. The booking and the planner show the `problem` as it is
  now; the worker (every 3 minutes, and after each sync) tells the support teacher and the teacher who booked, **once** for each time and kind. Either moves it in one step: the teacher as above, the
  support teacher with `GET /v1/teacher/support/sessions/{id}/slots` and `POST …/move`. The students are told when it moves.
- **The list** (`GET /v1/teacher/support-bookings?offset=&limit=`): every booking to come, and the past ones in pages (20, 100 at most), latest first.
- Notifications are of kind `support`; the booking teacher's open `/support-bookings/{id}`. Parents are told nothing, for now. No fines, no ranking.
- The panel's lists of sessions show who booked, the note, and a problem.
- **At the same moment:** whoever books, changes or cancels holds the teachers (the smaller id first), locks the support teacher's record, then the students (an
  advisory lock each), then the session and its requests, always in that order.

```
support_bookings   (id uuid, key, teacher_id → teachers, session_id, only_mine, maybe_known, note, cancelled_at, cancelled_by, cancel_reason) UNIQUE (teacher_id, key)
support_requests   + booking_id, asked (the student did), asked_topic_id, cancel_detail ('booker' | 'session')
support_sessions   + booked (made for a booking)
support_topics     + written (a teacher's own words; its names are apart from the office's)
```

## 37. Teachers' SAT results (built, for the admin panel; D55)

The CEO's statistics of the teachers' results: their students' SAT scores. Teachers post the students' score reports in
the Telegram group "Results Of SAT Makon"; a bot collects them, finds the student in HolliHop and credits each subject
to the teacher who taught it. The group's history before the bot is imported once.

### 37.1 What counts
- **Every result is kept**, whatever it scores: one row a sitting of a student (`sat_results`).
- A subject **earns points** for its teacher and its place by the **points table** (`sat_settings.points`): a score
  earns the points of the highest row at or below it. By default Reading and Writing 700 earns 1 point and each 10
  more half a point, to 6 at 800; Math 770 earns 1, 780 1.5, 790 2 and 800 2.5. The table's **first row is the
  threshold**: below it a subject earns nothing and doesn't count (`math_min` and `english_min` are kept as each
  table's first score). The `results_settings` right (13.1) changes the table and the statistics follow at once.
- **One teacher per subject**, from HolliHop (37.4), never from who posted. A student taught both subjects by one
  teacher counts twice for them. When two teachers taught the subject one after the other, a person **splits** it
  between them (37.8): each of them counts it as a top score with their share of the points, each share counts for
  that teacher's place, and the school counts it once.
- A student's **latest** score in a subject has its points, and cancels the points of their scores before it (D69,
  37.7); the student counts once in a period, with the sitting that has the points, else their latest.
- A subject credited to a teacher who taught the student it a month or less, or of a student who had left that
  subject's group more than 2 months before the test, **counts but earns nothing** (37.4): no points, no bonus.
- Each top score of a SAT date also pays one teacher a **bonus** (37.11).
- **HolliHop first**: a student it has in a group before the test counts for that group's teacher and branch. One it
  doesn't have in a group before the test (nobody with the name, nobody alike enough, or only one who joined after
  it) counts for the **Online department** (37.4), with a teacher or none. A result is `not_ours` only when a person
  says so, and then never counts.
- The **place** is the office of the group that taught the subject, the online office for an online result, or the
  one a person chose (37.8). Offices are placed in departments and regions (38.5); an office **left out** counts
  nowhere, in no figure.

### 37.2 The certificate
College Board offers no way to check a report, so a valid one is an **unchanged College Board download whose numbers
agree**. The PDF is read for the name, the test date, the total, the two sections, their printed ranges and the 10-digit
**record locator**; its producer, creator and title say whether it is College Board's own file (`validity`):
- `original`: College Board's own file, numbers consistent. The only kind the bot counts.
- `resaved`: the numbers agree but the file was saved again (printed from a phone, exported): may have been changed.
  The bot sets it aside; from the history it counts like a picture.
- `inconsistent`: **edited**: text drawn over the report's own, a total that isn't the sum, a score outside its
  printed range or not an SAT score, no locator, a test date before the digital SAT or still to come, a file older
  than its test. Always set aside, with what is wrong.
- `picture`: a photo or screenshot from the history, read by a person.

**A damaged file can't stop the reading.** The library that reads the PDFs goes round for ever on some damaged files and
asks for all the memory on others, so each PDF is read in a process of its own (the same program, `makonbook read-report`,
with no settings or secrets), which may take 80 MB on top of what it starts with and is killed after 20 seconds. A PDF
that ends it is unreadable, like any that isn't a report; the bot's log says "a PDF was given up". The teachers' homework
reads its PDFs with PDFium instead: it needs over 300 MB, and leaves out text drawn over the same text, by which an
edited report is known.

The same sitting sent twice is one result: the same locator, else the same date and scores with an alike name (or the
same sender when a name is missing). A better copy (a PDF after a picture) replaces the file; every message it came in
is kept (`sat_posts`, with a link to it in Telegram).

### 37.3 Names
College Board prints the name the student typed, in Latin letters; HolliHop has the office's spelling, often in
capitals, sometimes surname first or in Cyrillic. Names are compared as sets of words, in any order, each word folded to
one spelling first: Cyrillic written in Latin letters, apostrophes and accents dropped, the ways of writing one sound
made one (x, kh, h; q, k; ya, ia; -yev, -ev), doubled letters counted once; initials and patronymics left out, and a
name written as one word in one place and two in the other tried both ways. A name is **matched** without a person at 0.9 alike with every word at least 0.8, and
no rival within 0.05 among the students who studied before the test (the sender's own student wins among rivals).
Otherwise it waits for a person (`review`) with up to six students offered (0.8 alike and up), or is not ours (nobody
alike, or the one alike joined after the test). A student a person chooses is **remembered for the name**
(`sat_name_links`): the same name later goes to them.

**Claude checks names under 0.95** (D68). When no student who studied before the test is 0.95 alike, Claude Haiku
(`claude-haiku-5-5`, another with `SAT_NAME_MODEL`; off without `ANTHROPIC_API_KEY`) is asked about each of the three
closest of them at 0.8 alike or more: the certificate's name, HolliHop's name and the student's latest groups, and
whether they are one person (Cyrillic or Latin, spellings, a patronymic, words in any order; when unsure, no). It is
told that most of the office's administrators don't type names correctly (letters missed, doubled, swapped or swapped
for one that sounds alike, names written as they sound, joined or split, a familiar form of a first name), so a
likely mistyping of one name is the same name; a different first name is still a different person. Its
answer decides: **one yes** is matched (`Claude: the same person (why)`); **several** go through the rules for
namesakes above (the sender's own student, the one studying); **all no** waits for a person (`Claude: not the same
person (why)`). Each answer is kept (`sat_name_checks`, by the name folded and the student, with the edition of the
instructions it was given, `prompt`), so a name is asked about once, Match again included; an answer to an older
edition is asked again. When Claude is off or fails, the rule above (0.9) stands. A name a person linked never asks.

### 37.4 Who taught it
A group has one teacher at a time; the teacher can change, and another teacher sometimes covers a lesson. HolliHop
keeps this as schedule items with dates and a teacher. The teacher of a subject is **the one who taught the student it
last, if for more than a month** (D67). The student's groups of the subject that began on or before the test are read
with their schedule items, each item kept to the student's time in the group and to the test: from its first lesson to
its last, by its weekdays. That gives each teacher their **days with the student** (the items' spans added up, a span
that follows another within a day joined to it) and their **last lesson**; a day or two of cover never comes near a
month. Among the teachers with **more than 30 days**, the one whose last lesson is latest is credited (ties: more days,
then the lower id), in the group of that last lesson; so when the last teacher taught 30 days or fewer, the one before
is. When nobody taught the student the subject more than 30 days, the last teacher is credited all the same, and the
subject earns **no points and no bonus**. The subject comes from the group's discipline, else its name (MATH, ENG,
READING…). A group whose items name no teacher puts
the result in `review` ("HolliHop names no teacher"). HolliHop keeping one teacher twice is corrected in the settings
(`sat_teacher_merges`: the first counts as the second).

**Two months.** How long ago the student left doesn't decide whether a result counts, or for whom: but when they left
**that subject's group** (the last day in any of their groups of the subject) **more than 2 months before the test**,
the subject counts in every figure for the teacher who taught them last and earns **no points and no bonus** (D67;
two calendar months to the day still earn). Each credit keeps what HolliHop says (`studied_until`: the last day in
the subject's groups, or the test while still in one; `taught_days`: the credited teacher's days), worked out whenever
the result is settled, its student chosen, a credit given by hand or Match again run; NULL when HolliHop says nothing
(an Online credit, a teacher with no lessons with the student), which earns. A subject earns when `taught_days` is
NULL or above 30 and the test is on or before `studied_until` plus two months; in a split subject only the two
months count (its shares are a person's). The certificate says why one doesn't ("No points or bonus: left the group 4
months before the test", "taught them 3 weeks only").

**Online students** are often missing from HolliHop, or join a group there only later. HolliHop comes first: a student
it has in a group before the test counts for that group's teacher, whoever sent the report. When **it has no such
student in a group before the test** (nobody with the name, nobody alike enough to be sure, or only one who joined
after it; never several who fit, which wait for a person), the result counts for the **Online department** (`match:
online`): the first account that sent it (by the time sent) with a teacher (`sat_senders`, worked out or chosen in the
settings, 37.6 and 37.8) has that teacher credited with their subject, in the online office; every other subject
counts for the online office **with no teacher** (a credit with an office and no teacher: in the totals, the places,
the bands, the years and the best results, never in a teacher's row). With no such account, both subjects count with
no teacher. The online office is the one placed in the Online department (38.5), else HolliHop's office named Online.
It holds for College Board's PDFs from the bot and for the history's pictures alike (the bot takes no pictures, 37.5).
The subject is the one the teacher's groups teach, or, when all their groups are under a record merged into them, that
record's.

So a report the **SATMakon Support** account sends counts for Online with no teacher, and moves to a teacher once their
own account sends the same sitting: a sitting **sent again** is settled again whenever no person decided it. Support's
account is set to **Nobody** in the settings, so it is never given a teacher. Choosing an account's teacher settles its
results again at once; a result a person decided stays as they left it. The matching never marks a result Not ours by
itself: **Not ours is only a person's choice**, and it stays (Match again turns the old automatic ones into Online
results).

### 37.5 The bot (`makonbook results-bot`)
A Telegram bot in the results group (an admin, or Group Privacy off), long polling:
- every **PDF**, from anyone, is downloaded (20 MB at most) and taken in (37.2 to 37.4);
- it **answers every PDF**: counted (the student, the total and the sections, the sitting, then each subject with its
  points and whom it counts for: the teacher, or the Online department with no teacher; or why not: below the points
  table, no group of that subject before the test), already counted or saved, kept for the office to check (and why),
  not ours (the office marked it so), or not counted (unreadable, or not College Board's original report, and why); a
  counted one also gets a 🏆 reaction;
- a **picture** gets one reply asking for the PDF (once an album, once an hour a sender);
- a PDF that can't be read (damaged, or over the limits of 37.2) is answered as not a report, and the next one is taken;
- a file it can't take (Telegram or the database failing) is tried again, up to six times over about five minutes, and
  the sender is then asked to send it again;
- `/status@<the bot>` in the group answers whether it reads the group, and what to change if not;
- topics in `TELEGRAM_RESULTS_SKIP_TOPICS` (the DTM topic) are left alone; in a private chat it says where it works.

It checks itself when it starts and every ten minutes (its username, whether it is in the group and an admin, whether
it reads every message) and keeps what it found in `sat_settings` (`bot_*`, written at most once a minute while it
runs). Results settings shows it: Working, Needs a fix (what to change: the token, a webhook or another program reading
the bot, not in the group, not an admin), Not running (not heard from for three minutes), Not started, with when it was
last heard from and the last report it read.

### 37.6 The history (`makonbook results import <folder>`)
The group's export, read once: `manifest.json` and `files/` (each file with its message: topic, sender, caption, time;
for a picture, what a person read off it: name, date, scores, locator; and any problem seen). Never committed (students'
names and scores). Everything is checked before anything is stored; running it again changes nothing. PDFs go first,
then named pictures, then **pictures with no name**: each account's teacher is worked out from its other results (the
teacher credited in most of them, at least three and 70 %; `sat_senders`, set in the settings) and a nameless
picture is credited to the sender's teacher (`match: sender`); from an account with none, it waits for a person.

### 37.7 The statistics
The admin panel's SAT results → Statistics, for every admin (a branch admin sees the teachers credited in their
branches), made for the CEO: on a phone as much as a laptop, in plain words and pictures. The period is **this calendar
year so far** unless the address names another (`?from=&to=`, `?all` for all time): a year, all time or any days, and a
**place** (38.5): every department, **Online**, or **Offline**, then a region, then a branch when the region has more
than one (`?dept=online|offline&region=&office=`; Online offers neither, and `?office=` alone still works). Every figure
is the place's; offices left out count nowhere. A period with both ends at most a year apart is **compared with the same days a year earlier** (`compare`; 1
January to today against the same days of last year), each change an arrow and a figure, green up, red down, with words
for screen readers.

**The latest score** (D69). A student HolliHop knows (`student_id`) can sit the SAT more than once: in each subject,
the points are those of their **latest** counted sitting with a score in it taken while they were ours (still in the
subject's groups, or left two months or less before it, 37.4), and every sitting before it earns no points ("the
score of 2 May 2026 has the points"). A sitting after it, taken when they had left over two months before, earns
nothing itself and cancels nothing: the points stay with the latest sitting taken while they were ours, even when
the one after it is higher (D70). It is worked out over every branch's results, whatever the period or the place
looked at, and whenever the statistics are read: a new sitting takes the points from the old ones at once, in every
period. In a period, a student counts once a subject: with the sitting that has the points, else their latest there.
The sittings before keep counting (as top scores with 0 points, in the totals, places, bands and years) and keep their
bonus (37.11). Students HolliHop doesn't have aren't linked from one sitting to the next.

- **The header** (dark in both themes, the laurel made with Higgsfield): the students with a result of ours, those at
  **1500 or more**, the **average** of their best totals and the perfect 800s, each against the comparison.
- **The top teachers** on a podium under the stage's lights, with their portraits (37.10; a silhouette without one),
  ranked by **points** (37.1), with three boards: **Overall**, **Math** and **Reading and Writing** (each subject's
  points alone; `points`, `math_points`, `english_points`); ties go to more top scores, then the best score, then the
  name. Points are shown large, the top scores under them, the change in points. Then everyone else as a list with the
  portrait, the points as one bar by subject and the change. The table has every teacher.
- **How high the students scored** (`bands`): every student with a result of ours in the period, thresholds or not, by
  their best total (1500 to 1600, 1400 to 1490 and so on by hundreds, below 1000) or their best Math or Reading and
  Writing among the subjects credited to us (800, 750 to 790 and so on by fifties, below 600); the comparison's count
  as a thin bar under each.
- **Year by year** (`years`): each calendar year's students, those at 1500 or more, the average, the 800s, the top
  scores and the points (the place chosen, any dates).
- Points **by place** (each office with its department and region, its top scores by subject and those counted with no
  teacher, and the change) and top scores **by SAT date**, how the top scores spread above each threshold (with what
  each score earns), **how the rating works** (the two points tables), and
  the **best results** as an honour board (dark in both themes, gold lettering): the first place inside a laurel wreath
  between the portraits of their R&W and Math teachers (one teacher for both stands at the left, the two section scores
  facing them at the right in an arch of the same shape), then every other place on its line (places shared on equal
  totals, silver and bronze for the second and third) with the faces and names of who taught them (`top[].taught`; a
  subject counted with no teacher shows no face; a split subject has each of its teachers, with their points, and the
  first place's side shows the one with the biggest share, the others named under them).

Each chart has a table beside it. A teacher's page: the portrait, their points (and each subject's), their figures, by
sitting, score and group, and each student's result with the points it earned (a split subject's as "1.5 of 4", with
whom it is shared: `of`, `shared_with`; one that earns nothing as "0 of 2.5" with why, `no_points`). A subject that
earns nothing (37.4, or a later score has its points) counts in every figure with 0 points: as a top score, in the
totals, places, bands and years.

### 37.8 Checking results
SAT results → Certificates: every result, by status (to check, counted, not ours, set aside), newest sitting first,
with the name, scores, file and the teachers credited. Two more tabs (D70): **Improvements**, the students HolliHop
knows with more than one counted result, a row each with how many sittings, the first and latest total, the change in
the total, R&W and Math (latest less first; a section either doesn't show doesn't count) and the teachers, the biggest
rise first, a row opening to the student's sittings (the score history's table, with each sitting's teachers and a
link to its certificate); and **Self-studies**, the counted results with a subject that earns nothing because the
student studied for it on their own (they had left its groups more than two months before the test, or the teacher
taught them a month or less, `earns` of 37.4; a split keeps only the two months), any score, each with why. A
**teacher** filter keeps a teacher's results: credited in either subject, a split's share included, a record merged
into theirs counting for them; in Improvements, the students credited to them in any sitting. Every tab's count
follows the teacher and the admin's branches, not the search; someone kept to branches sees a student in
Improvements when any of their sittings is credited in them. A certificate's page shows the file (a PDF drawn by pdf.js in the
page, a picture as it is) beside what was read, the problems found, the student and the students offered (whether each
studied before the test and with whom), the credits, the status and the messages it came in. A person can **choose the
student** (the teachers are worked out again and the name remembered), **credit a subject** by hand (a credit set by
hand stays): to a teacher (in their group's branch), to a **place** (the Online department or a branch, from `places`;
never an office left out) with no teacher, or to both (the teacher in that place); or take the credit away, and the
subject counts nowhere. A subject two teachers taught one after the other is **split between teachers** (D65): 2 to 5
rows of a teacher (HolliHop's, each once), a place (their group's branch unless another is chosen, never one left
out) and points (above 0, two decimals at most); the last row's points are what is left of what the score earns, so
with two teachers typing one share fills in the other, and the shares must add up to it (a score earning nothing has
nothing to split). The credit keeps the biggest share's teacher and place, a teacher who had the credit keeps the
student's group, and the split stays when the result is matched again; crediting one teacher or a place, or taking
the credit away, ends it. Each share keeps its part when the points table changes (`sat_credit_shares` holds the
points as typed; the statistics count each share's part of what the score earns now). The bonus is never split (D66):
**Bonus goes to** chooses one share's teacher (`bonus_teacher_id`), else it goes to the share's teacher who taught the
student last for more than a month, else to the biggest share (`bonus`); each share shows what HolliHop says of its
teacher ("Taught them 5 months, until 3 June 2025", `taught_days`, `last_day`). Each credit shows its points and its
bonus, or "No points or bonus" with why (`earns`, `why_not`, `bonus`), or "No points" when a later score of the
student's has them, with a link to it (`replaced_by`; its bonus stays). The **score history** lists the student's
counted results and this one, oldest first: each sitting's total and sections, how each moved from the sitting
before, and which subjects' points it has (`history`), for following a student's improvements (a section of score
improvements may be built on it later). And **count**, set aside (with
why), mark not ours or send back to check.
Results settings (the `results_settings` right, 13.1): the **points table** (each subject's rows of a score and its
points, 200 to 800 in tens, each score once, points above 0 with two decimals at most; rows added and removed),
the **bonus table** (37.11), **Match again** (every result a person hasn't decided, matched again with HolliHop read
afresh and the rules as they are now: the accounts' teachers, the teacher who taught last for more than a month, the
two months, Claude's check of names; the results a person decided are credited again with their student kept, and a
credit a person gave keeps its teacher with what HolliHop says of them read again; it runs on the server in the
background, longer than a request may last, and the card shows how far it has come, then what changed),
teachers counted as one, and
each account's teacher: choosing one (or Nobody, or Forget the choice, which works it out from the account's results
again) settles the account's pictures with no name again at once, except those a person decided, and says how many
changed: its pictures with no name and its online students (37.4). Whenever an account's worked-out teacher changes,
they follow the same way. Merging a teacher into another moves their portrait to the second when it has none.

### 37.9 The API and data
Migration 00067: `sat_settings`, `sat_files` (each file once, by its SHA-256), `sat_results`, `sat_credits` (one per
subject), `sat_posts`, `sat_name_links`, `sat_teacher_merges`, `sat_senders`; 00068: `teachers.portrait_id`; 00069: the
portraits moved to `teacher_portraits` (37.10), the `online` match and the bot's health in `sat_settings`; 00078: the
points table (`sat_settings.points`) and the places (38.5); 00079: `sat_credit_shares` (a split subject's shares);
00080: the bonus table (`sat_settings.bonuses`), each credit's `studied_until` and `taught_days`, each share's
`taught_days`, `last_day` and `bonus` (one a split subject; the biggest share of each split made before), and
`sat_name_checks` (Claude's answers, 37.3); 00081: `sat_name_checks.prompt` (the edition of Claude's instructions).
Admins:
`GET /v1/admin/sat/stats` (with `bands`, `compare`, `years`, `points_table`, `place` and `places`; `?dept=&region=&office=`), `/bonuses`
(`?date=&dept=&region=&office=`, 37.11), `/teachers/{id}`, `/teachers?q=`, `/photos/{id}` (a
portrait or an account photo), `/results` (`status` or `view=self_study`, `teacher`, `q`, `page`; with `views`, the
other tabs' counts, and `teachers`, those to filter by), `/improvements` (`teacher`, `q`, `page`, 37.8), `/results/{id}`
and its `/file`, `PUT
/results/{id}/student`, `/credits/{subject}` (`{teacher_id, office_id}`, either null, or `{shares: [{teacher_id, office_id, points}], bonus_teacher_id}` to
split it; each credit answers its `shares`, `earns`, `why_not`, `bonus` and `replaced_by`; a result answers its
student's `history`), `/status`, `GET /students?q=&date=`, `/settings` (with the bot's health,
`bot`); the `results_settings` right `PUT
/settings/points`, `PUT /settings/bonuses`, `PUT`/`DELETE /merges/{id}`, `PUT /senders/{id}`, `POST /rematch` (starts it, 202) and `GET
/rematch` (its state, done of total, changed), `GET /portraits`, `PUT`
(the picture as the body) and `DELETE /portraits/{id}` (all under `/v1/admin/sat`). Commands: `results-bot`, `results
import <folder>`, `results rematch`, `results portraits <folder>`. Settings: `TELEGRAM_RESULTS_TOKEN`,
`TELEGRAM_RESULTS_CHAT_ID`, `TELEGRAM_RESULTS_SKIP_TOPICS` (deploy/DEPLOY.md), `ANTHROPIC_API_KEY` and `SAT_NAME_MODEL`
for Claude's check of names (37.3).

HolliHop is read whole for the matching: every student, group, teacher and enrollment, past ones included, which
takes a minute or two. The API and the bot read it when they start and keep it six hours; after that the old copy is
used while a new one is read in the background, and Match again reads it afresh (a copy under five minutes old
counts). The read never belongs to a request, which the proxy cuts off after a minute: a call that names HolliHop's
people waits for it at most 20 s, then answers 503 `hollihop_loading` with `Retry-After`, and the panel asks again,
saying that HolliHop is being read.

### 37.10 Teachers' portraits
The school's own picture of each teacher, the same dark studio for everyone (made from the teachers' photos with
Higgsfield's Seedream 5.5, which keeps the face; a faceless silhouette on the same backdrop stands in for the rest). They
are set in Results settings → Teacher portraits (the teachers working now and those with results, also
the ones HolliHop's people no longer carry, by the name on their results;
Upload crops to 3 by 4 and sends a JPEG of at most 960 by 1280), or all at once with `makonbook results portraits
<folder>` (each file named by the teacher's HolliHop id: `117.jpg` or `117-any-name.jpg`). A portrait is kept in
`photos`, linked by `teacher_portraits` (by HolliHop teacher id, so a teacher who left long ago and was never stored
can have one), and served at `/v1/photos/{id}` with no token, like a profile photo, so the app can show it too; a new
one gets a new id and the old one is deleted. It is not the teacher's account photo, which the teacher chooses: the
statistics show the portrait first, then the account photo. A teacher merged into another (37.8) is shown as that one,
portrait included: setting a portrait for a merged teacher sets the other's.
The portraits themselves are never committed.
**Support teachers** (36) have one like everybody who teaches: those the office added too (36.6, ids below zero; on the
list, with its own filter, while their account is on), also from their page in Support (36.2). Migration 00114 made the
photos they had on the Employees page (44) their portraits, where there was none.

### 37.11 Bonuses
SAT results → Bonuses (D66), for whoever sees SAT results (the `results` right): what each teacher earns for their
students' top scores of **one SAT date**, the newest with counted results unless another is chosen (`?date=`, from
the certificates' dates, each with its count), in a place (38.5, `?dept=&region=&office=`; never the Online
department). Each student's top score
in a subject pays the amount of the **bonus table** (`sat_settings.bonuses`, so'm; a score pays the highest row at or
below it, nothing below the first): by default Reading and Writing 700 pays 100 000 and each 10 more 100 000 more, to
1 000 000 at 790, and 800 pays 10 000 000; Math 770 pays 100 000, 780 200 000, 790 300 000, 800 400 000. Results
settings changes it (`results_settings`; scores 200 to 800 in tens, rising, amounts whole so'm above 0 and at most
100 000 000, none for a subject with no bonus) and the page follows at once.

- **One teacher a subject, never split**: the subject's credited teacher (37.4, merges followed), or in a split
  subject the share marked `bonus` (37.8). A student with two subjects can pay two teachers, or one teacher twice.
- **Each sitting pays in full**: a student's second sitting pays again, on its own date. A later score takes the
  earlier sittings' points (D69), never their bonus.
- **No Online**: the Online department has no bonuses. Results of its offices, and of students HolliHop doesn't have
  (`match: online`), are left out of the page and its dates; its filter offers the branches alone (`places.online` is
  empty, and an old `?dept=online` reads as the whole school).
- A subject that **earns no points** (37.4) pays nothing: listed under **Top scores without a bonus**, with the teacher
  it counts for and why. One with **no teacher** (a branch with no teacher) is listed under **No teacher to pay**, to
  be given its teacher on the certificate.
- The page: the date and the place, the total in so'm with the number of top scores and teachers, how many have no
  teacher and how many no bonus, a note when certificates of the date still **wait for a person** (their bonuses come
  once they are counted), then a card a teacher (portrait, name, branches, total, each top score with the student,
  subject, score and amount), richest first; every row opens its certificate, where the student (Find another) and the
  teacher are corrected; the table folded at the bottom.

`GET /v1/admin/sat/bonuses` answers `dates`, `date`, `place`, `places`, `total`, `teachers` (each with `items`),
`no_teacher`, `unpaid`, `waiting` and `table`.

## 38. The school's statistics (built, for the admin panel; D56)

The CEO's page of the whole school, at School → Overview in the admin panel, for the `school` right (13.1: the CEO, the IT moderator and managers) only
(`GET /v1/admin/school?year=&dept=&region=&office=`). Everything comes from HolliHop (but where its offices count,
38.5); nothing else is stored, and no money is shown. Every figure is the place's: the whole school, a department, a
region or a branch; offices left out count nowhere (their students, groups, lessons and leads).

### 38.1 What is read
HolliHop is read whole about once an hour, in the background (`internal/school`): its teachers, groups and their
timetables, every student with their status, card dates and how they heard of the school, every enrollment past and
present, every group's lesson days from 1 January two years back to the end of this month, and the CRM's leads made
since then with its list of lead statuses (38.3). The first read after
the API starts takes a minute or two; until it ends the call waits at most 20 s, then answers 503 `hollihop_loading`
with `Retry-After` (as the SAT results do, 37.9). After that an older copy is answered while the next is read, and
`as_of` says when it was.

### 38.2 What the figures mean
- **Studying now** is HolliHop's status 2 (Занимается). **In groups** is the students in a group's list that day and not
  yet gone (the school doesn't always close the enrollments of those who leave, 4.4). Groups, teachers and the hours a
  week are today's timetable: the slots that cover today, of groups with students.
- **Academic hours** are 90 minutes, one lesson (HolliHop's а.ч.). Hours taught are the lesson days held, called-off
  ones left out; a lesson's minutes go to the teachers of its slots, so a lesson with two teachers counts for each.
- **Students who came** are counted by the day their card was made, and by what they are now: **stayed** (studying,
  finished, paused, or left later) or **left after the trial** (status 5). Whether a trial lesson's lead came is the
  CRM's (38.3).
- **Who stopped** (left before finishing, finished, paused) is counted by when they stopped. HolliHop keeps no history of
  statuses, so that day is the end of their last group, or the day their card last changed, whichever came first.
- A **year** is set against the same days of the year before (the whole year before for a past year); this month against
  the same days of last year's. The years offered are those with ten cards or more.
- A student's **branch** is that of their group now, else of their last one, else of their card; each student counts in
  one branch. A teacher's branches are those of their groups now, else in the period.
- **How they heard of the school** is the card's AdSource as typed, in capitals; a dash or nothing is "not written down",
  and beyond the first eight the rest are "everything else".

### 38.3 Trial lessons
A trial lesson is a place in a regular group for a day, booked in HolliHop's CRM as a **lead** (`GetLeads`). The
lead's status says how it went, and each status has a type (`GetLeadStatuses`): **successful** is came to the trial
lesson (the school's "УСПЕШНО (Пришел на пробный)"), **unsuccessful** is didn't come ("НЕУСПЕШНО (Не пришел на
пробный)"), **pending** is put off, and **regular** is still being worked on (booked, or waiting for an answer). One
who doesn't come is called and the trial moved to a later lesson; the lead's status follows. Attendance can't tell
any of this: a new student's first day is marked absent with a "demo" note whether they came or not.

Leads are counted by the day they were made at the school (the CRM's times are UTC) and by their status now, in the
branch the lead names. The period's leads are `period.trials` (`leads`, `came`, `no_show`, `postponed`, `waiting`),
each status's count is `lead_statuses` in the CRM's order, and each branch and month has its `no_show`. The
students' cards are still what "came to SATMAKON", "stayed" and "left after the trial" count (38.2); the leads are
another list, so the page's funnel goes from the leads to the cards. Leads are read with everything else; when they
can't be (a key without the CRM), the rest is answered and `trials` is null.

### 38.4 The page
A dark header with its picture (the school lit at night, made with Higgsfield): today's four figures (studying, teachers
teaching, hours a week, hours this month) against the same day a year ago, the year and the place (38.5). Then today in more
detail; the year so far against the same days of the year before (who came, stayed, left after the trial, didn't
come to it, left, finished, paused, the hours), from first call to student (the leads, those who came to the trial,
the students who stayed, those still studying), who stopped, and the trial lessons (a bar a year of how the leads
stand: came, booked or still being called, put off, didn't come; the CRM's statuses in its table); month by month (a
choice of seven figures, the year beside the one before); what became of the students who came each month; the branches
inside the place, each with its region (choosing one shows the whole page for it); the teachers (sortable, with their students, the hours a week, this month, last month, the year and
the year before); courses and kinds of group; where new students come from; the week's timetable as a grid of weekday
and starting hour; and how the figures are counted. Every chart has its table.

### 38.5 Departments, regions and branches
HolliHop has offices and nothing about how the school groups them, so the panel keeps it (`office_places`, `regions`;
migration 00078; `internal/places`): each office, by HolliHop's id, is in the **Online department** (`online`, not a
branch: it has no region), an **offline** branch of a region, or **left out** (`excluded`: counted nowhere, on either
page). The migration placed the offices by name: Minor and Novza in Tashkent, Buxoro in Bukhara, Guliston in Gulistan,
Online online; Drujba, AP, Texnopark and Yoshlar Markazi left out. An office nobody placed counts as offline with no
region until someone does.

School → Branches (the `school` right): every office the school knows (HolliHop's now, those of old groups, those SAT
results were credited in), the ones not placed yet first and flagged, each with its department and region; and the
regions, to add, rename, and remove once no branch is in them. A change shows on both pages at once. Endpoints:
`GET /v1/admin/places`, `PUT /v1/admin/places/offices/{id}` (`{department, region_id}`), `POST
/v1/admin/places/regions`, `PUT`/`DELETE /v1/admin/places/regions/{id}`; each answers the whole list, and a wrong value
422 `invalid_places`.

Both statistics take the place as `dept` (`online` or `offline`), `region` and `office`, and answer it as `place` (read
by the API: an office alone names its department and region) with `places`, what the filter offers: the online
offices, the regions with their branches, and the offline offices with no region yet. The panel's filter
(`components/PlaceFilter`) is the department as three buttons (All, Online, Offline); Offline adds the region, and a
region with more than one branch adds the branch.

## 39. Push notifications (being built; D60)

What the `notifications` table holds (23.5) also reaches the person's phones, when the app is closed. The phone app
asks for permission, gets an **Expo push token** and registers it; the worker sends through Expo's push service,
which hands on to Apple and Google. The web shows the same rows in its drawer and gets no push.

### 39.1 The shape
- **The notification row is the outbox.** The features write their notifications as before, inside the event's own
  transaction (assignments, rating, exams, support), or with `push.Notify` for the columns 23.5 did not have. A row
  with `pushed_at` NULL is the pusher's to take. Nothing else is needed for an event to be pushed.
- **A phone belongs to a session** (`push_devices`: the token, tied to an `auth_sessions` row or to a parent's
  `parent_sessions` row). A session that is revoked or expired gets nothing: logging out, a password change, a
  merge, an account's deletion need no code here.
- **A phone notifies for what it shows.** When a student or teacher registers a phone, the same token under any
  other session goes (another account, a parent's children). When a parent registers it, the accounts' go and the
  other children on that phone stay.
- **At least once.** A delivery is leased while it is sent; what the push service could not take is tried again
  (15 s, 1 min, 5 min, then every 15 min) until the notification is too old to matter (its `expires_at`; a day
  after it was written when it has none). A phone shows a repeat once: every message carries a collapse id.
- **Nothing piles up.** With no sender configured the pusher marks rows taken, so switching push on later sends
  nothing old; the migration marked every row that existed.

### 39.2 Registering a phone
`PUT /v1/me/push-device {token, platform, lang?, channels?, app_version?}` (204), `DELETE /v1/me/push-device`; for a
parent `PUT` and `DELETE /v1/parent/push-device` (one registration per child, with the same token). The token must
look like an Expo push token (`422 invalid_push_token`). `channels` are the Android notification channels the app
has made on the phone: a notification goes to its category's channel when the phone has it, else to `general`,
else to Expo's default channel (Android shows nothing for a channel that does not exist). `lang` is the language
of what exists in several (a parent's). `GET /v1/app/config` says `push: true` when the server sends: the app asks
for permission only then.

The app deletes its registration before it logs out. A logout the server never hears of would otherwise leave the
phone notified for an account it no longer shows.

### 39.3 Sending
The worker's pusher (`internal/push`, every 3 s; `makonbook push run` runs it alone):
1. takes rows nobody has taken (500 a pass, in one transaction with their deliveries) and gives each a delivery per
   live phone of the person whose category is not switched off;
2. sends due deliveries to Expo, 100 a request: title, body, sound, the app icon's number (the unread list), the
   Android channel, a collapse id, and `data {v, nid, kind, cat, link, for}`. `for` is whose it is (`student:123`,
   `teacher:5`, `parent:<child>`): a phone that shows someone else by then leaves it alone. `link` is the row's link,
   a path in the web app; the phone app maps it to its own screen;
3. reads the receipts 15 minutes later: a phone Apple or Google no longer knows (`DeviceNotRegistered`) stops being
   sent to until it registers again; refused credentials go to the admins' Telegram, hourly at most;
4. deletes deliveries after 14 days and pushed-only rows after 2.

`PUSH_PROVIDER`: empty (nothing is sent), `log` (development: written to the log) or `expo`; `EXPO_ACCESS_TOKEN`
only when the Expo project has "enhanced security" on; `PUSH_QUIET_HOURS` (`22:00-07:00`, or `off`).

### 39.4 What a row can say about its push
`inbox` false: pushed only, never listed (a friend's chat message, "class in 30 minutes"). `category`: what it can
be switched off as, when its kind alone does not say. `dedup_key`: the same event is told once. `collapse_key`: a
later one replaces an earlier one on the phone. `not_before`, `expires_at`. `texts`: other languages. `device_id`:
one phone of a parent's alone.

**The quiet hours** (the school's time zone, 22:00 to 07:00 unless set otherwise; each person can switch them off):
what can wait comes when they end; what is only worth knowing now (the Arena) is dropped; what would be too late
by then (it expires before they end) comes anyway.

### 39.5 What a person switches off
`GET` and `PUT /v1/me/notification-settings` (`{categories: [{id, enabled}], quiet_hours}`; a change names only
what changes). Everything is on until switched off. It concerns pushes only: the list always gets its rows.

| Whose | Categories |
|---|---|
| Student | `homework` (work from a teacher and its deadlines), `exams` (mid-term and final), `support`, `rating`, `classes` (a class starts soon), `reminders` (the streak), `news` (a new mock test, a competition), `arena`, `arena_chat` |
| Teacher | `teaching` (ratings due, re-checks, support requests, a homework read from a PDF), `homework` (reminders to give homework, 46.9), `arena`, `arena_chat` |
| Parent | `attendance`, `homework` (the support teacher marked the homework not done, 43.4), `rating`, `exams`, `office` |

A student's and a teacher's settings follow the account; a parent's are their phone's, for one child
(`/v1/parent/notification-settings`).

### 39.6 Parents
A parent has no account, only a session per child on a phone: their notifications are kept under the child
(`person_kind = 'parent'`, `person_id` the child's client id) and reach every phone that holds the child's code,
or one phone alone (`device_id`: the office's answer to that phone's report). `GET /v1/parent/notifications?lang=`
(100 at most, each with `read`) and `PUT /v1/parent/notifications/read {upto}`: each phone reads on its own, up to
a notification's id. The words are written in Uzbek, with Russian (and English) in `texts`; each names the child.
Their links are the phone app's own, and say which line of the page (`internal/push/parents.go`; older apps leave out what follows the `?`):
`/parent/attendance/{groupId}?day=`, `/parent/homework?day=&group=`, `/parent/rating?week=&group=`, `…?day=&group=` (a grade of one lesson),
`…?exam=&group=`, `/parent/report`: there is
no web app for parents.

### 39.7 What is told
Pushed with no change to what wrote them: a new assignment (23.5); a student's new rating and a teacher's
"ratings due today" (29), or of the week (29.12); a term exam's reminders, results, corrections and re-checks (35); every support event
(36). New kinds: `arena`, `practice`, `competition`, `reminder`, `attendance`, `office`.

### 39.8 Reminders: what is told on a clock
The worker's reminders (`internal/push/reminders.go`, every 5 minutes) read the features' tables and write
notifications for who should be told now and has not been (the row's `dedup_key`):

| What | To | When | In the list |
|---|---|---|---|
| "Homework due tomorrow: Ratios" (or "due today") | students of the group who haven't handed it in (homework and level checks: no finished assessment; an exam: no attempt since it opened with the sections asked) | a day before the deadline, not in its last 3 hours, not for work given less than 12 hours ago | yes |
| "Due at 18:00: Ratios" | the same | 2 hours before | pushed only |
| "Now open: Scheduled set" | the group's students | when work scheduled for later opens | yes |
| "Math A starts at 16:00", "Room 4. In 30 minutes." | the students whose days include today | 30 minutes before the day's first period (`lesson_days`, `schedule_items`); category `classes` | pushed only |
| "Support lesson at 17:00: Quadratics" | each student booked, and the support teacher once | an hour before | yes |
| "Keep your 5-day streak" | students with a streak of 2 days or more and no XP today, who have a phone registered | once, between 19:00 and 22:00 | pushed only |
| "Winter Cup starts at 20:30" | every student with a phone registered | 30 minutes before a published competition | pushed only |

A reminder about an assignment is deleted with it. Not told: a deadline that has passed, a student's own
absence.

The same pass tells what was added a little while ago, each once:

| What | To | In the list |
|---|---|---|
| "Mid-term exam, Math on 10 December", "10 December at 15:00, Room 4, 70 minutes." | the student of each seat of a sitting more than a day away (its last day has the exams' own reminders, 35) | yes |
| "New mock test: Day 11", or "100 new mock tests" when several are new | every student who used the platform in the last 45 days and may open it (a test for the school's students is not told to an account made in the app); only a test's first publication, for a day after it. Told once none has been published for 15 minutes, so a batch is one notice | yes |
| "New competition: Winter Cup" | every student who used the platform in the last 45 days; for a day after it is published | yes |

And what parents are told (39.6), written only for a child whose code some phone holds:

| What | When |
|---|---|
| "Ali darsga kelmadi" (absent), with the subject, the group and the day | 10 minutes after the lesson's end or the moment its attendance was finished, or its marks last changed, whichever is latest, with the SMS and the bot's message; nobody when the attendance doesn't look taken (43.4) |
| "Ali darsga kechikdi" (late), with the group and the day | 10 minutes after the lesson's attendance was closed (a mark the teacher sets right at once is not told wrong), for lessons closed in the last 6 hours |
| "Yangi baho: Math A" | with the student's own notification of a new rating (29), in its transaction |
| "Haftalik baho: Math A", "Ali: 21–27-dekabr haftasi uchun baho qo‘yildi." | with the student's own notification of a week's first rating (29.12) |
| "Imtihon natijasi: Mid-term exam, Math" | when a term exam's results are published (35) |
| "Ofis javob berdi", with the answer | when the office handles a report: to the phone that wrote it alone |
| "Ali: uy vazifasi bajarilmagan" (homework not done), with the subject, the group and the day | when the support teacher finishes a check that marked the child not done, unless they were absent (43.4); kind `homework`, the parent's category `homework` |

All of a parent's wording, in Uzbek with Russian and English beside it, is in `internal/push/parents.go`, but the
homework's and an absence's (the app's notice, the SMS and the bot), which is in `internal/homework/texts.go`.

### 39.9 The Arena: telling a player who is away

Whoever has the Arena open (a stream, 32.9; the web's tab counts) sees a request, a challenge or a message there
and then, and is told nothing more. A player with **no stream open** gets a row instead (`internal/arena/away.go`,
kind `arena`), so the phone's Arena closes its stream when the app goes to the background. In the quiet hours the
pusher drops these (39.4); `arena` and `arena_chat` can each be switched off (39.5).

| What | To | In the list | Notes |
|---|---|---|---|
| "Friend request": "Aziz K. wants to be friends in the Arena." (`/arena/friends`) | the one asked | yes | once per pair and direction, however often it is asked again |
| "You're friends now": "Bonu A. accepted your friend request." | the one who asked | no | |
| "Aziz K. challenges you": "Math Blitz, best of 3. Open the Arena to answer." (`/arena/rooms`) | the one invited | no | lives as long as the room (30 minutes); a new challenge from the same host replaces it on the phone |
| A friend's message: their name, the text (140 characters) (`/arena/chat/dm-<id>`), category `arena_chat` | the other one | no | direct messages only, never the global chat or a match's; only once the message has passed the check (33), never one taken down; one per conversation and direction in 30 seconds, the latest replacing the one before on the phone |
| "Evening Cup starts at 19:00": "Be in the Arena when it starts: a match you miss is lost." (`/arena/cups/<id>`) | the cup's players | yes | once, 10 minutes before the start |
| "Your cup match is starting": "Evening Cup: you play Bonu A. Open the Arena now, or the match is lost." | a player whose tie waits for them | no | once a tie, while the grace runs (32.12) |


## 40. Courses, grades and the exam plan (D61)

What the office agreed on 2026-12-12 for the exams after the paper sittings (35). The course grade (40.1 to 40.3)
and the test library's import, review and PDFs (40.5) are built; the rest is the plan, in the order of 40.8.

### 40.1 Courses (built)
A **course** is a group's stretch between two finals: it runs from the day after the group's previous final (or
from the start, before its first) to its next final, on the day of that final's main sitting in the group's subject.
The same HolliHop group goes on from level to level (renamed, though not always), so a course is never read from
the group's name: **finals end courses**. A group whose level is put off sits another final later, which ends
another course. A course with no final yet is the **current** one; its grade is **so far** until its final is
published.
- What falls in a course: the group's exams whose main sitting (in the group's subject) is on one of its days,
  with every result of those exams (a retake belongs to its exam, whenever it is sat), the ratings of the group's
  lessons on its days (29), and results entered by hand (30) awarded on its days.
- An exam with no main sitting yet belongs to no course.

### 40.2 The course grade (built)
Each student of a group has a grade for each course of the group they have something in: a **percent** (one
decimal) and, from it, a **letter and points** on a scale the office sets. Four parts, each a percent:
- **Teacher assessment**: the mean of the student's ratings in the course (each rating's mean of the five, out
  of 10), as a percent; from the switch to weekly ratings on (29.12) one a week.
- **Monthly exams**: the mean of the course's monthly exams. With **Drop the lowest** on and three or more of them,
  the lowest is left out.
- **Mid-term** and **Final**: the mean of the course's exams of that kind (normally one each).
- An exam's result is the student's latest published, checked paper of it, right answers out of the questions; a
  published paper marked **absent, late or annulled counts as 0** until a checked paper of the same exam (a
  retake) replaces it. A student with no paper in an exam (they joined later and weren't seated) has no result for
  it. A result entered by hand counts as an exam of its kind.
- **Weights** (settings, 40.3): teacher assessment **10**, monthly exams **20**, mid-term **30**, final **40**,
  out of 100. A part the student has nothing in yet is left out and **the others are scaled up** to make 100:
  after a mid-term of 80 % with ratings of 90 % and monthly exams of 70 %, the grade so far is
  (10 × 90 + 20 × 70 + 30 × 80) ÷ 60 = 78.3 %.
- **The scale** (settings): the letter whose lowest percent the grade reaches. By default the usual US one:
  A from 93 (4.0), A− 90 (3.7), B+ 87 (3.3), B 83 (3.0), B− 80 (2.7), C+ 77 (2.3), C 73 (2.0), C− 70 (1.7), D+ 67
  (1.3), D 65 (1.0), F below (0).
- Nothing is stored: every answer works the grade out from what is recorded, with the settings of the moment.

### 40.3 Who sees it, and the API (built)
- **The examiners** (the `exams` right) in the admin panel, on **Grades**: a group, its courses (the current one
  first), then each student's ratings, each exam's result, the four parts and the grade; and the settings
  (`grade_settings`, one row: the four weights, which add up to 100, Drop the lowest, the scale).
  `GET /v1/admin/grades?group_id=&course=`, `GET|PUT /v1/admin/grades/settings`.
- **Students** (enrolled) on Grades in the web app: each of their courses, newest first, with the grade, the
  parts with their weights, and each exam's result. `GET /v1/me/grades` (403 `enrolled_only` for free accounts).
- Parents and teachers: later (40.6).

### 40.4 The exam plan (planned)
- **Levels** are a list the examiners keep (Foundation, Pre-SAT, Advanced to start with): each with its usual
  length in weeks and its plan, such as monthly exams in weeks 4 and 8, the mid-term in week 6, the final in week 12.
  Any of it can be changed.
- **A group's level** is set by the examiners (never read from the name), from a day; the course's week counts from
  there.
- **The plan only reminds.** To do lists what the plan says is coming ("Pre-SAT Math mid-term: 3 groups, week of
  12 January"), and **only an examiner schedules an exam**, when they choose: before, after, or with no plan at
  all. A group that has to wait for its next level simply stays, and the reminders follow its course.

### 40.5 The test library (built; Remake and Reorder planned)
- **Tests** (admin panel, Exams → Tests) are for the `exams` right only (examiners, the CEO, the IT moderator):
  nobody else reads a test, its questions or its PDFs. A test (`exam_tests`) has a code, a title, a subject, a level
  (in words until levels exist, 40.4), the kinds it suits (monthly, mid-term, final; none means any), its modules
  (title, minutes, directions), a note, where it came from (an import or an old variant, 35.1) and its state:
  **importing**, **failed** (it can be tried again), **to review** or **ready**. A ready test a sitting has is **in a
  sitting**: nothing of it changes any more and it can't be deleted (`409 test_used`).
- **Formats differ from test to test**: a test is its modules and its numbered questions (`exam_test_questions`, in
  the practice bank's content format), multiple choice or written, with a passage or not; a Foundation test need not
  look like the SAT.
- **Its PDFs** are in MakonBook's private bucket: the **original** (an import's upload), the **booklet** and the
  **key**. The booklet is laid out in LaTeX by the **typesetter**, a sidecar with no network (`cmd/typesetter`): a
  cover with the shield, two columns, the watermark **"SAT MAKON"**, page numbers at the foot, and the **answer
  sheet** at the end (the student's name, group and date, the test's code and a QR code with the content's stamp, a
  box per module, a mark in each corner, so that a scan can fill a paper in later). The key has each answer and its
  explanation. After a change the worker makes them again, once, a few seconds later.
- **Import**: an examiner uploads a PDF (at most 40 MB and 160 pages; scanned or digital, with or without a key)
  with the subject, a title, the level and the kinds. In the background (a job of the worker, which picks up where it
  was after a restart), Claude finds the modules (their pages and the numbers of their first and last question)
  and the key, then reads each module into questions **page by page**: the module's pages are one document,
  cached, and each request copies the questions that start on one page. The numbers missing or read only in part
  are asked for again by number, four at a time, in two rounds at most; what is read is kept in the job as it
  comes, so Retry asks only for what is still missing. A tenth of a module may stay unread (kept as "?", flagged,
  not solved, for the examiner to copy from the original); more fails the import and says which questions and how
  each came back (not in Claude's answer, without its text, or without its choices). The worker logs what each
  read gave back, by question number. Then Claude
  finds each figure on its page, cuts it out and redraws it, compares the drawing with the cut (and keeps the cut when they
  differ), then solves every question twice, each time on its own. When the two solutions agree their answer is
  kept, else the key's, else the first solution's. What needs a look is **flagged**: the solutions disagree, the key
  gives another answer, a solution failed, a figure couldn't be redrawn, or part of it couldn't be read. The page
  shows the step and how far it is; each job keeps its tokens. The model is `claude-opus-5-6` unless
  `EXAM_IMPORT_MODEL` says another.
- **An answer that doesn't fit its format** (`internal/platform/claudemodels`): the models after 5.5 can stop with
  `schema_enforcement_failed`, and what they wrote until then is no answer. The same request mostly stops in the same
  way again, so the model before it, at the same price, is asked once (`claude-opus-5-5` after 5.6, `claude-sonnet-5-5`
  after 5.6). This holds for the test import, Mako (34.3) and the reports' fixes (9.6); homework has its own ways
  (46.3). That is why the 5.5 models are still named in the code. A figure's place can be null (it isn't on the page)
  or lie between two pixels.
- **Review**: the test beside its original (Original, Booklet and Key; each question links to its page of the
  original), the questions to check first. An examiner changes a question (its text, choices, answer, explanation,
  skill from the bank's list, difficulty, which picture of a figure is used, or a picture of their own), adds one or
  takes one out, and marks each checked. **Approve** needs every question answered, none flagged and unchecked, and
  the PDFs made from the questions as they are (`409 test_incomplete` says what is left). Changing a ready test's
  questions sends it back to review; changing its details keeps it approved. A ready test can be reopened for changes
  until a sitting has it.
- **A sitting** is given a ready test of its subject that no sitting has (`paper_id`), those that suit the exam's
  kind first; the form shows its booklet, to read and download.
- **The API**: `/v1/admin/exam-tests` (list with `can_import`; import, the PDF as the body; one, change, delete;
  `…/retry`, `…/build`, `…/approve`, `…/reopen`, `…/files/{original|booklet|key}`, `…/questions`,
  `…/questions/{n}` and its `…/checked`, `…/questions/{n}/figures/{name}`). `409 test_used`, `test_busy` (being read
  or laid out), `test_incomplete`, `test_state`, `import_off` (no Claude key, bucket or typesetter on the server);
  `422 invalid_test`; `413` for a PDF over 40 MB or a picture over 5 MB.
- **Remake** (planned): a new test on an old one's plan (each question's section, skill, type and difficulty), with
  new numbers, wording, choices and figures, solved again, reviewed and approved like an import.
- **Reorder** (planned): the same questions in another order, with the choices' letters moved, so neighbours get
  different copies; the answer sheet knows each copy, so typing still works.

### 40.6 Who sees what of a test (planned)
- **Monthly exams**: once their results are out, students and their teachers see the test, its key and each answer.
- **Mid-terms and finals**: the result only, as a percent, to students and to teachers alike; never the test or
  its key.
- Teachers see their groups' results and grades, read only.

### 40.7 Not decided
- Whether students keep seeing right, wrong or skipped for each number of a mid-term or final (35.5), or the
  percent alone.

### 40.8 Order
1. The course grade (built).
2. The test library, import and review, the PDFs, choosing a test in a sitting; the exam variants move in (built).
3. Levels and the plan's reminders.
4. Remake and Reorder.
5. What teachers see (40.6).
6. Later: reading answer sheets from scans.

## 41. The Foundation course (being built; D62, D63)

> Since D72 this model is **every course's** (section 42): what follows holds for each course, under its own id and
> paths; the Foundation course keeps the paths named here. Who opens what (41.4) and the group's position (41.10)
> are replaced by the lesson flow (42.3).

SAT MAKON's new Foundation Math course: the three Foundation workbooks rebuilt as 36 lessons in 12 units, with
every exercise of the books (7,415) checked by computer algebra. It is written in the private repository
`nazacd/satmakon-curriculum` (its `docs/integration-plan.md` is the plan of this work) and is **never committed
here**. Built in `internal/foundation`. Phase 1 (41.1–41.5) loads and serves the content; phase 3 (41.6–41.12, D63)
adds practice, marking, progress, the group's position and due dates.

### 41.1 The course package
- The curriculum repository's `tools/export_course.py` writes one JSON file, the **course package**
  (`satmakon.package/1`, its `docs/package-schema.md`): the course, the countries and units of the route, the month
  tests, the 36 lessons (the plan from the outline and the written lesson), every exercise with its set, the
  figures (SVG text) and the maths macros, and where it was built (the git commit). Every field has a
  **visibility**: `student`, `reveal` (with the answer, or when the student asks), `teacher`, or `server` (the
  machine check `sym`, never sent). The exporter already moves the hints and solutions of "your turn" exercises
  out of the lesson's content, so `content` can go to students whole.
- `makonbook foundation import <package> [--dry-run] [--min-status final|review|draft] [--allow-dirty]` checks
  everything first (schema, every id named, the route holding every unit once and in order, lessons 1…n, pass marks
  as fractions, figures, each lesson's status at least `--min-status`, default `final`; a package made from
  uncommitted changes only with `--allow-dirty`) and stores nothing unless all of it passes. A package whose hash
  differs from the live version's becomes a **new version, live at once**; the same package changes nothing.
  `foundation status` lists the versions. Deploy: `deploy/import-foundation.sh` (DEPLOY.md, "The Foundation course").

### 41.2 Tables
```
foundation_versions (version PK, package_hash, git_commit, commit_date, dirty, course jsonb, imported_at)
foundation_lessons  (version, lesson_id, number, status, meta jsonb, content jsonb, reveal jsonb, teacher jsonb)  PK (version, lesson_id)
foundation_items    (version, item_id, set_id, lesson_id, step, student jsonb, reveal jsonb, note, sym jsonb)    PK (version, item_id)
foundation_sets     (version, set_id, data jsonb)                                                               PK (version, set_id)
foundation_figures  (version, path, body)                                                                     PK (version, path)
```
`course` holds the route as students see it (course, countries, units with checkpoints, tests, lesson titles,
macros). Item ids (`F2-03-0113`) never change in the curriculum, so later progress, kept by course and item, keeps
across versions. The course's id in the API is **`math-foundation-v2`**: the old roadmap `math-foundation` used the
same lesson ids (`m-f-01-01` …), so progress must never be keyed by lesson id alone.

### 41.3 The API
- Served only while `FOUNDATION_V2=true` (otherwise 404); the import works either way.
- `GET /v1/me/foundation` (students with a phone, teachers): the course, the countries (with flag codes), the units
  with their stop, lessons (`state` open or locked, `lock: enrolled_only`) and checkpoint (questions, pass percent),
  the month tests, the macros, `free_lessons` (3 for a free account, else null). `404 no_course` before an import.
  Each stop has its university's **`logo_url`** (`internal/foundation/logos.go`): the stop logos of 22.7 by the
  university's slug, also with or without a leading "the" and under a short list of older names (`kaist` is also
  `kaist-korea-advanced-institute-of-science-and-technology`), else the universities' logo (24) whose id, name or
  short name has that slug; null when neither has one. A missing logo is added as a file in the curriculum's
  `logos/` (22.7: `curriculum import` takes the course's stops too) or in the universities' data.
- `GET /v1/me/foundation/lessons/{id}`: the plan (steps with their sets, worked examples and "your turn"
  exercises; the practice lists), the unit, the previous and next lesson, the written lesson, every exercise it
  names **as printed** (only worked examples with their answer), their sets' instructions (English and Russian),
  the figures (SVG text: shown as images, never as markup) and the macros. A free account past its 3 lessons gets
  `403 enrolled_only`, any other locked lesson `403 lesson_locked` (41.4). For students it also holds the lesson's
  `state`, their `progress` and `attempts` (41.9).
- `GET /v1/me/foundation/lessons/{id}/items/{item}/reveal`: a "your turn" exercise's hint, solution and answer
  (404 for any other exercise).
- `GET /v1/teacher/foundation/lessons/{id}` (teachers only, else `403 forbidden`): the same lesson plus the teacher's
  notes (timing, board, questions with answers, "stuck", fast and support students, homework), every hint and
  solution, every exercise's answer and the notes on exercises.
- Nothing of the content is in this repository: tests use a made-up package (`internal/foundation/fixture_test.go`).

### 41.4 Who opens what (D62, D63; replaced by 42.3)
- A lesson is `done`, `open` or `locked` for a student (41.9). For a student of a group of the course, the group's
  lesson flow decides (42.3: `lock: not_started`). Otherwise lesson 1 is open and another opens when the lesson
  before is done (`lock: previous_lesson`).
- Free (registered) students: the whole map; the first 3 lessons, strictly in order; the rest `enrolled_only`.
  Enrolled students without a Foundation group: strictly in order.
- Teachers: every lesson, no progress. A locked lesson, its "your turn" reveal and checks, and its practice answer
  `403 lesson_locked` (`enrolled_only` past a free account's limit); a checkpoint or month test opens with the
  lesson it follows.

### 41.5 The apps
The web shows the course with a lesson reader (one step at a time, worked examples line by line, "your turn"
exercises, mistake boxes, the summary) and a teacher's view; the phone shows the reader to students. While the
course answers, the web shows it **in place of** the old `math-foundation` roadmap to the students who have that
roadmap (their group's course or their onboarding choice): its card on Roadmaps and the dashboard, its map in the
roadmaps' map layout (countries, walls, the stops' logos, the month tests on the path), and the old roadmap's
pages lead to it; teachers get the course's Curriculum, the group's Foundation tab and its due dates instead of the
old roadmap's. While it answers 404 the old roadmap shows as before.
- **The old course hidden** (the phone too, which still knows only the roadmaps): while `FOUNDATION_V2` is on and a
  version is imported, the roadmaps treat `math-foundation` as never imported (`roadmap.WithHidden`): `GET
  /v1/me/roadmaps` (and onboarding's answer) leave it out; its map, lessons and level checks or homework answer
  `404 not_found`, and so does an assessment of it that no assignment names (an assigned one still opens); groups'
  roadmaps (`GET /v1/teacher/groups/{id}/roadmap`) and the teachers' curriculum leave it out. Its progress stays in
  the database, untouched (D62: kept, not shown). With `FOUNDATION_V2` off everything is as before.
- `GET /v1/me/foundation` says whose course it is: `yours` is true for a student in a Foundation group (its
  `group_name`) or who chose Foundation Math in onboarding (the stored choice `math-foundation`, unchanged, now
  means this course); the apps show the course's card by it. Maths is
LaTeX with two macros, `\hla` and `\hlb` (blue and orange highlights, KaTeX syntax: colours without `#`).

### 41.6 Answer forms and fields (in the package)
The curriculum's marking contract (its `docs/marking.md`) adds to the package: `sets[id].answer_form` and
`items[id].form` (student: `value`, `expand`, `factor`, `reduce`, `simplify`, `solutions`, `interval`, `pairs`,
`line`, `free`), `items[id].input` (student: `{parts: [{kind, label?, vars?}]}`, one part per machine check;
kinds `number`, `expression`, `solutions`, `interval`, `pairs`, `values`, `line`, `points`, `sign`, `yesno`, and
`self` for exercises a person marks) and `items[id].fast` (**server**: per part the expected value as an exact
rational, or null). The import checks them (known names; as many parts as `sym` checks, or one without `sym`; a
`self` part exactly for `check: teacher`; `fast` one entry per part, each a rational) and stores `fast` in
`foundation_items.fast`, never sent. A package without them still imports; its practice answers `409 not_markable`.

### 41.7 Marking
- The API marks; the apps never do. A part of kind `number` with a `fast` value, in an exercise of form `value`,
  typed as a plain number (an integer, a decimal with digits on both sides of its point or comma, a fraction of
  integers; anything else, "5." too, goes to the marker, so Go marks only what the marker reads the same way) is
  marked in Go: equal is
  `right`, a fraction not in lowest terms (or over 1) is `form` ("Reduce the fraction."), else `wrong`. Everything
  else goes to the **marker** (`internal/platform/marker`): `POST /mark {item, form, sym, answer, parts}` (`answer`
  always: `answer_corrected` when there is one, else the book's `answer`; the form rules read it) →
  `{result, parts: [{result, read, message}]}`, `POST /read {kind, text}` → `{read}` or `{message}`, at
  `FOUNDATION_MARKER_URL`, 5 seconds a call. Results: `right`, `form` (equivalent, not in the asked form; says
  what is asked), `wrong`, `unreadable` (says why). Marks are kept in memory (20,000, least recently used out),
  by item, form, check and book answer, and the parts with spaces normalised.
- No marker, or no answer from it: `503 marker_unavailable`; nothing is used up and what was typed is kept.
- **Limits per person** on what reaches the marker: "your turn" and own-pace checks share 60 calls a minute;
  previews have their own 120 a minute, so typing never uses up the checks (`429 rate_limited`, `Retry-After: 60`).
  Marks the API makes itself (the fast path) and marks and readings from its cache don't count; a test's submit is
  never limited (it is bounded by the test). So one account cannot keep the marker's few workers busy for everyone.
- The marker is the curriculum repository's `tools/marker` (Python, SymPy), its image built on the server from the
  checkout's root (`docker build -f tools/marker/Dockerfile -t satmakon-marker:latest /opt/satmakon-curriculum`: it
  shares files of `tools/`) and never pushed; compose runs it on the internal `mark` network with the `marker` profile
  (DEPLOY.md, "The marker").

### 41.8 Practice
- **Kinds**: a lesson's `warm_up`, `classwork`, `homework_core`, `homework_extra`, `level_check`, `extra_practice`;
  a unit's `checkpoint`; a `month_test`. `POST /v1/me/foundation/attempts {kind, place}` (place: the lesson, unit or
  test id) returns the student's open attempt or starts one (students only, `403 students_only`); one open attempt
  per student, place and kind; after a finished one a new one may start (practice again). An attempt keeps its
  exercises and the course version they come from.
- **Own pace** (warm-up, class work, homework, extra practice): `POST …/attempts/{id}/items/{item}/check {parts}`.
  Two wrong answers at most; `form` and `unreadable` use no try. Right, or the second wrong answer, makes the
  exercise final and brings its answer. The attempt finishes when every exercise is final. Exercises a person marks
  (`self`) come with their answer; the student says `POST …/self {right}`: final, never scored. Class work is the
  student's alone: nobody else can change it (D62).
- **Tests** (level check, checkpoint, month test): `PUT …/answers {answers: {item: [parts]}, seconds: {item: n}}` as
  they go, `POST …/submit` (optionally with the last answers): everything is marked at once (four marks at a time),
  only `right` counts, unanswered is `blank`; `passed` against the pass mark from the package (`pass`, kept on the
  attempt). Checkpoints and month tests have a time limit of 3 minutes an exercise, rounded up to 5 minutes
  (`deadline_at`); they are practice only, so a late submit is marked and flagged `late`. A marker outage keeps the
  answers and the test open.
- **Retakes**: a level check after a finished one swaps each exercise for one the student has not had (in any
  attempt) of the same set and difficulty from the lesson's **free pool**; when none is left it keeps the exercise.
  The free pool is the exercises of the lesson's sets that the course names **nowhere**: not in any lesson's
  practice lists (warm-up, class work, core and extra homework, level check), worked examples or "your turn", nor in
  any checkpoint or month test. Own-pace sets show answers, so an exercise of a fixed list must never turn up in a
  test, nor a test's in practice.
- **Extra practice**: after a level check with wrong answers, up to 3 exercises of each set it had wrong (10 at
  most), from the same free pool, unseen first, never the level check's own nor any exercise of one of the
  student's open attempts (a retake under way); `409 no_extra_practice` otherwise.
- **Defence in depth**: an own-pace set never shows the answer of an exercise that is in one of the student's open
  tests until that test is submitted (the item is still final).
- **Locks and work under way** (a deliberate rule): the lock is checked when an attempt starts. An attempt already
  started keeps working (checks, answers, submit, XP, done) even if the lesson locks again later, for example when a
  teacher moves the class back ("Today: lesson 5"): a student's own work is theirs (D62).
- **"Your turn"**: `POST /v1/me/foundation/lessons/{id}/items/{item}/check {parts}`: any number of tries, nothing
  counts; a student's are logged. **Preview**: `POST /v1/me/foundation/preview {kind, text}` → the marker's
  reading (within the limit of 41.7). Parts: as many as the exercise's fields, 1–200 characters, no control
  characters (`422 invalid_answer` with `fields`).
- Answers reach a student only as above: final own-pace exercises, self-checked ones, submitted tests.

### 41.9 Progress and XP
- **A lesson is done** when its level check is passed (best ≥ pass) and every core homework exercise is final in
  some attempt (D62). The map gives every lesson its `state`, `lock` and `progress` (level check best, passed,
  tries, pass percent; core homework final/total; per practice kind `new`, `in_progress` or `done` with its
  attempt; the core homework's due date), each checkpoint and month test its `progress` (open, best, passed,
  tries, an open attempt, due date) and time limit, and `group_lesson` and `done_lessons`. The lesson gives its
  `state`, `progress` and the student's `attempts`. All of it is keyed by `math-foundation-v2` and item ids, so it
  holds across versions.
- **XP** (spec 27), through gamification's hook, once per thing: an own-pace set finished the first time (per
  lesson and kind) and a level check finished the first time, `AssessmentXP` (15) + 1 per right answer; a level
  check passed the first time, `LevelCheckPass` (20); a checkpoint finished the first time, 15 + right; a month
  test, `AttemptXP` (30) + right; work with a due date finished by it, `OnTimeXP` (10); every lesson done,
  `GraduationXP` (200, key `graduation:math-foundation-v2`). Event kind `foundation`. The response of the check,
  self-check or submit that finishes an attempt carries `xp_awarded`: the XP that request added (these events and
  the rewards of the quests they completed; gamification's `HookAwarded`), for the end summary; 0 on every other
  response, and when nothing new was earned. The backfill does not
  rebuild them yet.

### 41.10 The group's position ("follow the class", D63; retired by 42.3)
Kept only to seed the lesson flow once (42.3). `PUT …/position` answers `410 position_retired`.
- `foundation_group_position` holds each Foundation group's **anchor**: on `since` the group was at `lesson`. The
  group's lesson today is the anchor's lesson plus its **held** lesson days from `since` to yesterday (at most the
  last lesson): a lesson day (29.7) is held when attendance was taken for it, in the app (a session) or in HolliHop
  (its records); a group that has never taken attendance counts its scheduled lesson days instead. So after the
  6th held lesson from lesson 1 the group is at lesson 7, from that lesson's day until the next is held.
- The **default anchor** is lesson 1 on the later of the group's start (its schedule's first day) and the day the
  course was first imported; it is written the first time the group's position is needed, so it never moves.
- A teacher's one tap, `PUT /v1/teacher/groups/{id}/foundation/position {lesson}`, writes a new anchor: that lesson,
  today, set by that teacher.

### 41.11 Teachers
Every current teacher of the group (`TeachesGroup`, as 23) of a Foundation group (`409 not_foundation_group`
otherwise; `403` for anyone else):
- `GET /v1/teacher/groups/{id}/foundation`: the position (42.3) and the flow, the extra stops, the progress table (every student enrolled now × lesson: state, level check best and passed,
  core homework final/total; checkpoints and month tests best), and the due dates with who finished by them.
- `GET /v1/teacher/groups/{id}/foundation/students/{client_id}`: that student's attempts with every exercise's
  state, their latest 500 answers ("your turn", checks, self-checks, tests) and the exercises with answers. Read
  only: there is no endpoint to change a student's work (D62).
- `GET /v1/teacher/foundation/today`: the teacher's Foundation groups with a lesson day today, each with its
  position (42.3), for Today's "Today: lesson N" (a small endpoint beside `/v1/teacher/lessons`, which stays as it
  is).
- **Due dates**: `POST /v1/teacher/groups/{id}/foundation/due-dates {kind, place, due_at}` for a lesson's core
  homework, a unit's checkpoint or a month test (one per group and thing; again moves it), `DELETE
  …/due-dates/{id}`. The group's students get a notification (kind `assignment`, "Due: …", link `/foundation`, once
  per date and time). A student's attempt started afterwards links the due date; the student sees it in the map
  (`homework_due_at`, `due_at`) and the attempt. The teacher sees, per student, when they first finished and
  whether by the date. This is deliberately not an assignment of section 23 (whose model is SAT bank questions and
  roadmap assessments): no fixed lists beyond the course's own, nothing graded apart.

### 41.12 Tables (migration 00077)
```
foundation_items          + fast jsonb (server only)
foundation_attempts       (id uuid, student_client_id → students, course, place, kind, version → foundation_versions,
                           item_ids text[], state jsonb, pass, deadline_at, due_id → foundation_due_dates, started_at,
                           updated_at, finished_at, late, correct, total, percent, passed)
                           one open per (student, course, place, kind)
foundation_answers        (id, student_client_id, course, attempt_id → foundation_attempts (null: "your turn"),
                           lesson_id, item_id, kind, parts text[], result, marks jsonb, fast, created_at)
foundation_group_position (group_id → groups, course, lesson, since, set_by_teacher → teachers (null: the
                           schedule), updated_at)  PK (group_id, course)
attendance_records        + index (group_id, date): the held lessons' lookup
foundation_due_dates      (id uuid, group_id → groups, course, kind, place, due_at, teacher_id, created_at,
                           updated_at)  UNIQUE (group_id, course, kind, place)
```
`state` holds per item id: `parts` (typed last), `tries` (wrong answers), `result`, `final`, `marks` (per part:
result, read, message), `seconds`.

### 41.13 Next
1. The gamification backfill for the course's XP.
2. The phone (the curriculum's integration plan, phase 4).

## 42. One course model, the lesson flow, extra stops (D72)

The owner's decisions are the curriculum repository's `docs/workflow-plan.md` (sections 1–3; 4–7 are later
steps). Built in `internal/foundation` (the package keeps its first course's name), migrations 00082 and 00083.

### 42.1 Courses
- Every course is a package of section 41.1, imported with the same command (`makonbook foundation import`): its
  `course.subject` (`math`, `english`) and `course.level` (`foundation`, `pre-sat`, `advanced`) choose the course,
  whose API id is **`<subject>-<level>-v2`** (`internal/foundation/course.go`). The Foundation package says `math`,
  `foundation`: it stays **`math-foundation-v2`** with every row it has (in production since 17 December). The
  package's own `course.id` (`m-f`) is kept in the route only.
- `foundation_versions.course_id` says whose a version is; versions stay **one sequence** across courses, each
  course's latest is live, the same package again changes nothing. Lessons, items, sets, figures and passages
  belong to a version; attempts, answers, due dates and flows carry the course. A course replaces the **old
  roadmap** of its subject and level (`<subject>-<level>`, spec 22) while it is live: `roadmap.WithHidden` gets
  every live course's old id (41.5's rule, for each).
- **Whose course**: a student's groups (now) whose discipline or level reads as its subject and level
  (`roadmap.GroupCourse`, 22.2), or a free account's onboarding choice of the old roadmap; `yours` per course.

### 42.2 Item types (package fields)
- `items[id].input.parts[0].kind: mcq` with **`choices`** (student: `[{letter, text, figure?}]`, two or more,
  distinct letters) and **`key`** (server: the right letter, one of them). The answer is one letter, any case;
  the key is right, another letter wrong, anything else `unreadable` ("Choose one of the letters.", no try used).
- `kind: grid_in` with **`accepted`** (server: one or more numbers: integers, decimals, fractions). The answer is
  a number (an integer, a decimal with a point or a comma, digits on either side or both, a fraction of integers,
  a leading minus), right when it **equals** one of the accepted exactly (as rationals: `3.5` = `7/2` = `14/4`);
  anything else `unreadable`. The preview reads it in Go.
- Both have one part, no `sym`, no `fast`, no `form` needed, and `check: auto`; they are marked in Go
  (`fast: true` on the answer), never by the marker. Kept in `foundation_items.choice_key` and `accepted`.
- **Passages**: the package's `passages: {id: {id, title?, text, text_ru?}}` and an item's `passage: <id>`. The
  lesson, attempt, teacher's student work and extra stop answers carry `passages` (by id) beside `sets`.
- The import checks all of it (known kinds, one part, letters and key, numbers, the passage named, no choices or
  key or accepted elsewhere). The curriculum's exporter will write them.

### 42.3 The lesson flow
- A group's **places** in a course, in order: each lesson, followed by the **extra stops** its teachers added
  after it. Each place is **not yet**, **learning** or **done** for the group, with who moved it and when. Kept as
  actions (`foundation_flow_actions`: start, done, extra_stop, undo; never changed); the state is their replay.
- Any current teacher of the group (`TeachesGroup`):
  - **start learning** a place: the first place not done, when nothing is learning (`409 place_not_ready`);
  - **confirm done** the place learning: the teacher's approval is enough (`409 place_not_learning`);
  - **add an extra stop** after the place learning, or after the last done one when the next has not started
    (`409 extra_stop_not_here`): it belongs to that place's lesson and goes after the extra stops already there,
    not yet. No limit;
  - **undo** the last start, done or extra stop added: a start back to not yet, a done back to learning, an extra
    stop out of the flow (its students' work stays theirs). `action` must name it (`next.undo.id`; missing: `422`,
    another: `409 flow_changed`), so a second tap never undoes a second step; `409 nothing_to_undo`.
  Each request names the place the teacher saw (`place`, `after`), so a second tap or another teacher's action in
  between is refused. A start and an extra stop tell the group's students (enrolled now) a notification (kind
  `assignment`, once per action) linking `/foundation/lessons/<id>` or `/foundation/extra-stops/<id>` (another
  course: `/courses/<course>/…`).
- **Setting the group's lesson** (owner, 24 December): `POST …/flow/lesson {lesson, reason?}`, and its dry run
  `POST …/flow/lesson/preview`.
  - **"Where is your group?"**: a teacher of the group sets the group's current lesson once at rollout
    (`flow.setup`: `done` once the group was set up by a set or a teacher's own start or done; `suggested` the
    setup's guess: the seed's lesson, else lesson 1). Where the group is now is `flow.at` (`{id, kind, lesson_id,
    lesson, title, state}`: the place learning, else the next to start). Any size, no reason, no review. New groups the same
    (lesson 1 by default).
  - A set makes the places before the lesson **done, taught outside the app** (`done.outside`, a mark apart from a
    teacher's done) when they were not, the lesson learning, and the places after it not yet: an extra stop after a
    reopened lesson goes back to not yet, its content kept. **Later changes**: any lesson, any time, the same way.
  - The **preview** answers the effects without changing anything: the places that become done outside the app
    (`outside`) and those that reopen (`reopened`, the extra stops among them in `extra_stops`), where the group is
    and the `jump` (lessons, back negative), whether it is the `setup`, `needs_reason`/`needs_review`, the start and
    ends `before` and `after` and `late_change`, and the students told.
  - Every set is an action (`set`) kept with who, when, from, to, the jump, the reason, the course start it implies
    (the first one: its day less the lessons before it on the lesson days) and the planned and expected ends and
    late days before and after; **Undo** restores the exact state before it, like any action. The students are told
    ("Your group is at lesson N").
  - **Large jumps**: a change of **3 lessons or more** (forward or back) after the setup needs a `reason`
    (`422 reason_required`), applies at once, and waits for a manager's review (`needs_review`); the admins' chat
    (the Telegram alert path, `alert.Notifier`) is told, with a link to the panel.
- **Lessons taught outside the app**, for the group's students: they can open, read and practise them but owe
  nothing there (no level check or core homework required, never counted as missing: the progress table shows the
  student's own state and `taught_outside`), and they count as done for `done_lessons` and the course finished
  (graduation XP). Moved back before such a lesson, it is the group's to do again (no longer outside the app); a
  student's own work is never deleted. A teacher may still set a due date on it (catch-up).
- **Students of a group** of the course: **lesson 1 is always open**; another place opens when the teacher has
  started it, **or** has marked the place before it done (they may start early); otherwise `lock: not_started`. The map's lessons carry `group_state` and
  the group's `extra_stops`; `group_lesson` is the furthest lesson started. A student in several groups of a course
  opens what any of them opens. **Students without a group**: in order by their own done (41.4). Free accounts:
  the first 3 lessons, as before.
- A student who has not passed a lesson's level check when the group goes on **keeps going**: nothing blocks them;
  the lesson stays not done for them and its level check open (workflow plan 8.1, built as proposed).
- **Seed**: every group of a live course gets its flow stored (`foundation_group_flows`) by the **seed job**: the
  worker runs it as it starts (after the migration) and every hour for new groups; `makonbook foundation seed`
  runs it on the deploy; again it changes nothing. A group with an anchor of the old count (41.10), or a
  Foundation group whose schedule began before the migration (`foundation_flow_cutover`), is seeded **once** from
  the old count **as it stood at the cutover** (lesson days held up to the day before): the lessons before its
  lesson started and done, that lesson started, all `by_migration` (undoable like a teacher's); its course start
  is the anchor's day less the lessons before the anchor's, on its lesson days. Any other group, and every other
  course's, starts with nothing started. **Reads never write**: a group not stored yet is laid out as its seed
  would be (the same, however late), with `next.undo` null; its first action stores it.
- **Lessons by id**: the flow is kept by lesson and extra stop ids, so a new version that inserts or reorders
  lessons keeps every place's state. A not yet place behind the furthest place the group has reached is
  `skipped` (a lesson put among those it passed): open to its students, and the group goes on after its furthest
  place (`next.start`); the delays count only what is ahead. A lesson removed from the course leaves the flow: its
  actions stay in the log, read as nothing (an extra stop after it goes with it); were it learning, nothing is.
- The old one tap `PUT …/position` answers **`410 position_retired`** (to a teacher of the group). The position
  keeps its old fields for the apps released before the flow, filled from it: `anchor` (the position's lesson,
  the day its place started, else the course start, else today; `set_by` `teacher` with `teacher_id` when a
  teacher started it, else `schedule`; `updated_at` the flow's last change), `held` 0, `counted` `schedule`.
  The new web and phone screens ship with this API (deploy them together).
- Endpoints (each also under `/v1/teacher/groups/{id}/foundation/…` for the Foundation course):
  `GET …/courses/{course}/flow`, `POST …/flow/start {place}`, `POST …/flow/done {place}`,
  `POST …/flow/extra-stops {after}`, `POST …/flow/undo {action?}`. The group's page (`GET …/courses/{course}`) holds
  the flow, the position (the lesson of the place learning, else of the next to start), the extra stops and each
  student's cell for each.

### 42.4 Paths
- `GET /v1/me/courses`: the live courses, math first, then by level, with `yours`, the group, `group_lesson`,
  `done_lessons`, `free_lessons` and `web_path` (`/foundation`, else `/courses/<id>`).
- Every path of section 41 under a course: `/v1/me/courses/{course}` (the map), `…/lessons/{id}`,
  `…/lessons/{id}/items/{item}/reveal` and `…/check`, `…/preview`, `…/attempts`, `…/attempts/{id}` and its
  `items/{item}/check`, `…/self`, `…/answers`, `…/submit`, `…/extra-stops/{id}`;
  `/v1/teacher/courses/{course}/lessons/{id}` and `…/today`; `/v1/teacher/groups/{id}/courses/{course}` and its
  `students/{client_id}`, `due-dates`, `due-dates/{id}`, `position`, `flow…`, `extra-stops/{id}`. An unknown course
  is `404 not_found`, one not imported `404 no_course`; a group of another course `409 not_course_group`
  (`not_foundation_group` on the Foundation paths). An attempt answers only on its own course's paths.
- The **Foundation paths stay**: `/v1/me/foundation…`, `/v1/teacher/foundation/…`,
  `/v1/teacher/groups/{id}/foundation…` are `math-foundation-v2`'s, the same answers (the released phone app and the
  web use them).

### 42.5 Extra stops
- An extra stop belongs to a lesson and a group (`foundation_extra_stops`). Its exercises are **chosen by the API
  when it is added**, from the live version, and kept (its `version`), so it never changes:
  1. **review**: the lesson's exercises the group's students (enrolled now) got **wrong** most often in its
     **own-pace work** (warm-up, class work, core and extra homework): by how many students, then how many wrong
     answers; at most **8**; markable, not self-checked; **never a test's item** (any lesson's level check, a
     checkpoint, a month test, an extra stop's level check), whose answer a groupmate who has not taken that test
     would see there. Own pace: each shows its answer once that student's own item is final.
  2. **fresh set**: exercises of the lesson's **free pool** (41.8: its sets' exercises the course names nowhere)
     that none of the group's students has had in any attempt and no earlier extra stop of the group took, a set
     at a time in turn; at most **12**.
  3. **level check**: for each of the lesson's level check exercises, one such exercise of the **same set and
     difficulty**; the lesson's pass mark. Chosen before the fresh set.
  The students' own draws (extra practice, level check retakes) never take an exercise of an extra stop of their
  groups (any part), so none is seen before it is met there.
  When a pool runs short it takes fewer: `short` names the part (`review` when nothing was missed, `fresh`,
  `level_check`) and `notes` says it in words. An empty level check can't start (`409 no_items`).
- Students practise it as attempts of kinds **`stop_review`**, **`stop_fresh`** (own pace) and
  **`stop_level_check`** (a test, untimed), `place` the extra stop's id; only a student of its group, when it is
  open to them. A **retake** of its level check swaps each exercise as the lesson's retakes do (one the student
  hasn't had, of the same set and difficulty, from the free pool, never another extra stop's; none left: it
  stays). Their answers are kept under the stop's lesson. A **passed** new level check **passes the lesson's**
  level check (so the lesson is done once its core homework is), with the lesson's pass mark, only when it has
  **at least two thirds** of the lesson's level check exercises (rounded up: 10 → 7; a full one has them all) and
  **every exercise was new** to the student (in no earlier attempt of theirs); otherwise it is practice, and the
  extra stop itself is still done (owner, 24 December). The student's and the teacher's extra stop say it:
  `counts_for_lesson`, `level_check_size`, `level_check_needed`; a short one that doesn't count says so in
  `notes`. A locked lesson's `403 lesson_locked` (or `enrolled_only`) carries `fields.lock`: `not_started`,
  `previous_lesson` or `enrolled_only`. XP as a
  lesson's practice (spec 41.9; keys `foundation:<kind>:<stop id>`; another course's XP keys start with its id,
  `math-pre-sat-v2:<kind>:<place>`, and its graduation is `graduation:<course id>`). An extra stop is done for a student when its
  level check is passed (without one: when what it has is finished).
- `GET /v1/me/courses/{course}/extra-stops/{id}`: the student's view (counts, state, progress, attempts);
  `GET /v1/teacher/groups/{id}/courses/{course}/extra-stops/{stop}`: every exercise with its answer and how often
  the group missed each review exercise. The teacher's progress table has each student's cell per extra stop.

### 42.6 Delays (admin panel)
- Per group of a live course (not removed, with a schedule running): the **course start** (the first place
  started, or the seed's estimate); the **planned end**: the course's lessons laid one a lesson day (29.7: the
  schedule's weekdays between its dates, with the admins' cancelled and added days) from the start, the start
  counting when it is one; the **expected end**: the places not done (extra stops included) laid one a lesson day
  from today (from tomorrow when a place was finished today and the next not started), or the day of the last done
  once all are; the **delay**: the extra stops, in lessons; `late_days`: expected less planned. Past the end of a
  group's schedule (every slot ended) the days go on on its last slots' weekdays, flagged `beyond_schedule`, so a
  late group always has its ends.
- `GET /v1/admin/courses` (the live courses), `GET /v1/admin/courses/groups?course=&office_id=` (the groups by
  branch and name: course, teachers, the place it is at, lessons and places done, extra stops, delay, start,
  planned and expected end), `GET /v1/admin/courses/groups/{id}` (that, the flow with its log, the extra stops,
  removed ones too). The **`courses`** right (13.1): managers, the CEO and the IT moderator see all; admins their
  branches. The panel's **Courses → Delays** page and a group's page.
- **Jumps** (sets of a group's lesson) are kept as their own records, never rewritten: date, teacher, from, to, the
  jump, the reason, planned and expected end and late days before and after (`jump_list` on a group's page). A
  forward jump is not counted as lessons taught in the app (`lessons_outside` apart from `lessons_done`); the row has
  `jumps` (after the setup, not undone) and `open_reviews`.
- **Reviews**: `GET /v1/admin/courses/reviews[?all=true]` (the large jumps waiting for review in the admin's
  branches, or every one), `POST …/reviews/{id}/review` (marked reviewed by the admin), `POST …/reviews/{id}/undo` (a
  manager's undo, logged as theirs, `by_admin`; only while it is the group's last action, else `409 flow_changed`).
  An undone jump (by its teacher or a manager) leaves the review: not in the default list, its log entry no longer
  `needs_review`, not reviewable; its record stays in the jump history with `undone_at`.
  The **`course_reviews`** right (13.1: managers and methodists; the CEO and the IT moderator have every right);
  branch admins keep the Delays page and the groups' pages but not the reviews (`403`). The panel's **Courses →
  Reviews** tab, hidden without it.

### 42.7 Tables (migration 00082)
```
foundation_versions     + course_id (the API's course id; existing versions math-foundation-v2)
foundation_items        + choice_key, accepted text[] (server only)
foundation_passages     (version, passage_id, data jsonb)  PK (version, passage_id)
foundation_versions     course_id keeps its default math-foundation-v2 (a binary from before still imports)
foundation_attempts     kind + stop_review, stop_fresh, stop_level_check (added NOT VALID; 00083 validates it)
foundation_flow_cutover (since): when the flow replaced the old count
foundation_group_flows  (group_id → groups, course, seeded_lesson, started_on, created_at)  PK (group_id, course)
foundation_extra_stops  (id uuid, group_id, course, lesson_id, version → foundation_versions, review, fresh,
                         level_check text[], pass, short text[], teacher_id, created_at, removed_at)
foundation_flow_actions (id, group_id, course, action start|done|extra_stop|undo|set, place, undoes → an action
                         (unique), teacher_id, by_migration, created_at; a set's setup, from_place, jump, reason,
                         est_start, planned/expected before and after, late before and after, needs_review,
                         reviewed_at, reviewed_by; by_admin (00084))
```
The tables keep their `foundation_` names. Down removes the new tables and every other course's rows.

### 42.8 Next
The homework rule and the support teacher's check are section 43 (workflow plan step 2); then support teachers'
accounts and booking, weekly ratings and the parent app.

Since D73 a lesson's progress (the map, the lesson, the teacher's table) also has `homework`: the core homework by
the homework rule (43.1).

## 43. The homework rule, the support teacher's check, parent alerts (D73)

The owner's decisions are the curriculum repository's `docs/workflow-plan.md` (sections 4, 5 and 7: step 2).
Built in `internal/foundation` (the rule), `internal/tutor` (Mako on a course's exercise), `internal/people` and
`internal/sync` (the parents' numbers, 12.5), `internal/homework` (attachments, the check, the alerts),
`internal/parentbot` (the parents' Telegram bot); migrations 00085 to 00092.

### 43.1 Homework done in the app
- A lesson's core homework is **done in the app** (`homework.done_in_app`) when every exercise is final, every
  **mistake** is **revised** and **three similar problems are right** for each mistake.
- A **mistake** is a core homework exercise whose **first** final result (over the student's core homework
  attempts of the lesson) is wrong after its two tries. A self-checked exercise is never one (it has no tries), nor
  can a later attempt, once the answer was shown, undo a mistake.
- **Revised**: its solution opened (`POST …/homework/mistakes/{item}/solution`: the exercise with its answer and
  what was typed, and the lesson's worked examples (their lines) and "your turn" exercises of the same set with their hints and
  solutions) **and** gone over with Mako (`…/mako`, 34.6). Mako is required only where he is: an enrolled student
  while he is set up (`mako_required`); a free account, or Mako off, revises by the solution alone. So it does when
  the student **asked and he couldn't answer** (out of reach, declined, or the school's day used up: 200 with
  `explanation` null and `unavailable`; the mistake is `asked`, `foundation_revisions.asked_at`). The student's
  **own daily limit** doesn't count as asked: `429 tutor_limit` with `error.next_at`, the next midnight. An
  explanation costs one message, and so does a refusal, once: Mako declining is remembered
  (`tutor_threads.refused_at`), and asking again gets the same answer with no call. Homework mistakes are explained up
  to `TUTOR_DAILY_LIMIT` messages a day and never fewer than 50, more than any lesson's core homework has (34 at most), so one homework waits a day at most.
  A student who doesn't let the AI read what they write (45.1) revises by the solution alone (`mako_required` false);
  when they let it again, what is revised stays so (`asked_at` is set).
- **Similar problems** (`…/similar`): each an attempt of kind **`homework_similar`** (one exercise, place
  `<lesson>/<mistake>`, own pace, checked by `…/attempts/{id}/items/{item}/check`, no XP), one at a time until three
  are right. Similar: an exercise of the **same set** (so the same topic), never one the course names anywhere (the
  reserved exercises of 41.8), never harder. In order (the rule is one function, `chooseSimilar`; the owner may
  still change it): (1) an **unseen** one (in no attempt of the student's nor an extra stop of their groups) of the
  **same difficulty**; (2) an unseen **easier** one, the nearest difficulty first; (3) one the student answered
  **wrong** as a similar problem of **any** mistake of the set and never right since, the one tried longest ago
  first; (4) none: the mistake is **exhausted** and counts as done once revised
  (`foundation_revisions.exhausted_at`), so nobody is stuck. While all that is left is in another open practice
  (usually another mistake's similar problem) it isn't exhausted: `409 similar_open` names that attempt. Three
  right: `409 similar_done`.
- `GET …/lessons/{id}/homework` (the courses' and Foundation paths): the progress (`final`/`total`, `mistakes`,
  `revised`, `similar_done`, `done` (mistakes with both), `similar_right` per mistake, `exhausted` (the mistakes that
  ran out before three), `done_in_app`, `mako_required`), `mako_next_at` (when Mako can be asked again, the student's
  own daily limit used up; else null) and each mistake (typed,
  solution opened, explained, asked, similar right/tried/needed, exhausted, done, the similar problem open), with the
  mistakes' exercises and answers. The map's and lesson's `progress.homework` and the teacher's table's
  `lessons[].homework` carry the progress. The student's own work: whatever the lesson's lock now.
- Tables: `foundation_revisions` (student, course, lesson, item: solution opened, explained and its tutor thread,
  asked, exhausted); the attempts' kinds gain `homework_similar` (00086 NOT VALID, 00087 validates).

### 43.2 Support teachers attached to teachers
- `support_attachments`: each teacher has **at most one** support teacher; a support teacher (of 36.1) serves
  several. The panel (the support right, a support teacher of the admin's branches; a branch admin attaches only a
  teacher of their branches' groups): `GET|POST /v1/admin/support/teachers/{id}/attached {teacher_id}`, `DELETE
  …/attached/{teacher}`, `GET /v1/admin/support/attach-candidates?q=`.
- A support teacher the office added (36.6) serves teachers like any other, and is never one to attach. Switched off,
  they serve nobody: all their teachers are detached at once. Joined to their HolliHop card, they keep their teachers,
  checks and marks; the card's own attachment to the account goes (nobody is their own support teacher). Attaching and
  detaching are in the support teacher's log.
- **No clashes**: attaching is refused (`409 lesson_clash`, `error.overlaps`: weekdays, both lessons' teacher, group
  and start) when a lesson of the teacher's groups starts **less than 15 minutes** from a lesson of another teacher
  already attached, on a weekday both have, while both schedule items run (`schedule_items`); the same group, and
  lessons without a check (online and individual ones, 43.3), never clash. `409 support_attached`: the teacher has another support
  teacher (detach there first).
- After each successful HolliHop sync the worker looks again (`ScanClashes`): a clash a schedule change made is
  kept (`support_clashes`) and told **once** to the managers (the admins' chat, `alert.Notifier`, with a link to the
  panel), and again when a new overlap joins it (another pair of groups, or another weekday: `told`); one gone is
  resolved. `GET /v1/admin/support/clashes`: open ones, then those resolved in 30 days (the
  panel's Support → Clashes).

### 43.3 The check
- The worker lays out the day's checks every two minutes (and after an attach or detach): one per **lesson day**
  (`lesson_days`) of a **group lesson in a classroom** (`lessons.AttendanceEnabled`: the learning type is `GROUP` and the
  office not an online one; the owner's rule of 2 Jan 2027: individual lessons have no homework check), whose teachers that day include one with a support teacher (who works and
  is on), for that support teacher. A check nothing was marked in follows the schedule and the attachments (one
  whose group has no support teacher any more goes). One with marks keeps its times and its marks, and goes to the
  support teacher attached now.
- **Their day** (`GET /v1/teacher/lessons?date=`, 8): beside their own lessons (`lessons`: individual ones too, when
  HolliHop's schedule has them), a support teacher gets `attached`: that day's group lessons of the teachers they serve,
  with the room, the teachers' photos and the check's state (`check`; null on another day, or before it is laid out).
- **Only while attached**: a support teacher marks, takes back, finishes and reads only the checks of teachers they
  serve now, while they work and are on; otherwise `404` and the check isn't in their list.
- It **opens** 15 minutes before the lesson's start and can be marked until the day ends; then, unfinished, it is
  **closed** without alerts (`status`: open, finished, closed).
- It **covers** the homework given since the group's previous **finished** check, by the **school's days**
  (Tashkent): the app's homework of the **lessons** the group's flow started or set from the day of that check
  (`covers_from`, a date) until the day **before** this one (the first check: the last lesson taught before it),
  and paper or PDF homework the app doesn't know about. A started lesson **belongs to the group's first lesson day on
  or after** the day Start was pressed: that same day whether it was pressed before, during or after the lesson; the
  next one when pressed on a day without a lesson. So nobody is asked for homework not taught yet, and each lesson is
  asked for exactly once; one taught on Monday and started only on Tuesday is asked for one lesson later. The lesson
  days are the schedule as planned (`lesson_days`), with every day a lesson surely was (its attendance was opened, or
  its homework checked). When a lesson is **cancelled**, there is no check that day and a start waits for the next
  lesson day that stays; when it is **moved**, the start goes with it.
- For a student who **joined** the group later, the lessons taught before they joined are left out. A renewed enrollment is
  no new student: enrollments of the same group that overlap, or follow within **14 days** (`renewalGap`), are one
  stay, from the first one's day (`enrollments.joined`, worked out by the sync from HolliHop's whole history).
- Only the students on the group's list **now** are counted (`marked`, `not_done`), are `last`, and have their
  parents told; the group's teachers still see the mark of one who left.
- Support teachers (`403 not_support_teacher` otherwise), the phone app's swipe cards: `GET
  /v1/teacher/homework-checks?day=` (their checks, by time, with the teachers, the room, counts and `can_mark_now`), `GET …/{id}` (each
  student enrolled that day: name, photo, the app's homework of the lessons covered by 43.1 with `done_in_app` (null
  when there is none to do; a lesson taught outside the app owes nothing), the mark; `last`: the last mark's
  student), `PUT …/{id}/marks/{client_id} {done}`, `POST …/{id}/take-back {client_id}` (the last mark only:
  `409 mark_changed`, `409 nothing_to_take_back`), `POST …/{id}/finish {confirm?}` (with students not marked:
  `409 students_unmarked` with `error.unmarked`, unless `confirm`; a student the attendance marks **absent** needs no
  mark: they aren't counted; each card carries `attendance`, present, late, absent or null). `409 check_not_open` before it opens,
  `409 check_closed` after. Only the check's support teacher marks; the panel reads.
- The group's teachers: `GET /v1/teacher/groups/{id}/homework-checks` (60 days, each student's mark, who made
  it, and `attendance` as on the card). The student: `GET /v1/me/homework-checks`. Their parents: `GET
  /v1/parent/homework-checks` (the session's child only; finished checks of the last 60 days the child has a mark in:
  day, group, subject, done or not, the course lessons it covered since the child joined; not who marked; by the alerts' rule, 43.4, not of a lesson the child was absent from, nor before
  that is decided). The panel (read only, the support right): `GET
  /v1/admin/homework/checks?day=&office_id=`, `GET …/checks/{id}` (Support → Homework checks).
- Tables: `homework_checks` (group, day, support teacher, the day's teachers, starts and ends, covers_from, status,
  finished_at; one per group and day), `homework_marks` (check, student, done, by, when, order).

### 43.4 Parent alerts
Two kinds (`homework_alerts.kind`), by the same machinery:
- **`homework`**: when a check is finished, for each student marked **not done**, **once per check**, unless they were
  absent. One rule decides that (`presence` in `internal/homework`), for the alerts, again just before sending, and for
  the parents' list (43.3):
  - present or late: there, at once;
  - absent: absent only when **the absence itself is settled**, that is, the attendance is finished, nothing changed for 10
    minutes, and the doubt rule below doesn't hold the student back. Then nothing is told of the homework (one line in the
    log says so). Until then it **waits** (`homework_waits`; the app's notice too), so a student set right in time gets
    the homework alert;
  - pending, no attendance, or held back by the doubt rule: the attendance says nothing, and the homework is told **30
    minutes** (`AttendanceNever`) after the lesson's end.
- **`absence`**: for each student absent from a lesson, in **every** group with attendance taken (a support teacher or
  not), **10 minutes** (`AbsenceAfter`) **after the latest of the lesson's end, the moment its attendance was finished and
  the last change of any of its marks**, so a teacher filling in a forgotten attendance has 10 quiet minutes after the
  last mark; by SMS, bot and app alike. Never while the lesson runs, even when the teacher closed the attendance early.
  **Once per student and lesson**: the lesson is taken once (`absence_lessons`), and a later correction tells nothing
  more; one made before an SMS or a bot message goes stops it, and messages still waiting (for the morning, a new try)
  wait 10 minutes more after any change of the lesson's marks. Nothing is told more than 24 hours after the lesson's
  end, however late the attendance was finished.
- **An attendance that doesn't look taken** (`attendance.Doubt`): nobody is present or late, however it was closed; or it
  closed by itself and more than half of the students are absent. Then the absences of students **nobody marked** (pending
  until the finish) are not told: the log has a `skipped` line for each with the reason. A student a teacher or an admin
  **marked absent by hand is always told**, also alone in the group or with the whole group absent. Choosing "Absent" for a student the closing marked absent counts as by hand. When a mark is changed
  later, the same rules look at the marks as they are then (within the 24 hours): the lines go and the absences are told,
  or new lines say why not (`absence_held`); nobody is told twice.
- The student must **still be in the group**, both when an alert is written and when it is sent: on the group's list on the
  lesson's day and enrolled today or later (`still_in_group`; a renewal counts, by the day the stay began, `joined`).
- A lesson is one of one group, so a student with a Math and an English lesson the same day can bring their parents
  **two alerts** that day: each says its **subject**. The subject is what the group's **name** says
  (`satresults.GroupSubject`; math or English), else that of the **course its teachers follow in the app** (the last one
  they started a lesson of); when neither says one, or the name says both, the group's name stands in its place. Never
  HolliHop's discipline, which is often wrong.
- Each tells:
  - an **SMS** to each of the student's parents' numbers that is Uzbek (a foreign one is `skipped`), through the
    SMS gateway (`SMS_PROVIDER=playmobile`), in `PARENT_SMS_LANG` (uz, the default; ru or both): its text, or a
    Playmobile template with the variables `name`, `subject` and `date` (`group` is no longer one). A switch and a
    template for each kind: `PARENT_SMS=on` with `PLAYMOBILE_PARENT_TEMPLATE_ID`, `PARENT_SMS_ABSENCE=on` (off by
    default: it sends many more) with `PLAYMOBILE_ABSENCE_TEMPLATE_ID`. Both need `playmobile` (or `log` in
    development): its client tells a refusal from an unclear result; the message id is the alert's, the same on a
    retry;
  - a **Telegram** message from the **parents' bot** to each chat linked with one of those numbers;
  - the **app's** notice (39.6, kind `homework` or `attendance`) to the phones that hold the child's code.
- **From when**: absences go by SMS only for lessons that ended after `PARENT_SMS_ABSENCE` was turned on, and by the bot
  after it had a token: the worker writes when it first finds each on (`absence_channels`) and forgets it when off.
- Each is a row of `homework_alerts` (kind, check or attendance session, student, channel
  `sms`/`telegram`/`app`/`none`, target, status `pending`/`sending`/`sent`/`failed`/`skipped`/`unknown`, tries, error),
  unique per check or session, student, channel and target. The worker claims and sends them one at a time, every 30
  seconds.
- **Never twice.** Only a **clear refusal** is tried again, after 1, 5, 15 and 30 minutes and then every hour, until
  the alert is too old (below): no connection was made, the gateway or Telegram answered with a refusal (not 408, 502
  or 504, nor any 5xx of Telegram). When it isn't clear whether the message went (a timeout, a lost connection, a worker
  killed while sending) the alert is **`unknown`** and never sent again. A worker that is stopped finishes and records
  the one it is sending first. A chat that blocked the bot is unlinked.
- **Failures are told**: alerts that ended `failed` or `unknown` go to the admins' chat, at most **once an hour**
  (`ReportEvery`): how many of each kind and channel, and the reasons, with no name and no number.
- **Sending hours**: SMS and the bot's messages go only from **08:00 to 22:00** Tashkent time (`SendFrom`,
  `SendUntil` in `internal/homework`); one due later is sent at 08:00. An alert not sent **24 hours** after
  its check was finished or its lesson ended is `skipped` ("too late"), or `failed` when it was refused until then. Just
  before sending, the student must still be in the group, the number must still be one of the student's parents' (12.5), or the chat still linked with one, and
  the attendance must still say so (absent for an absence, not absent for homework); else `skipped`. The app's push
  has its own quiet hours (39).
- The log: `GET /v1/admin/homework/alerts?day=&office_id=` (both kinds, by the lesson's day; numbers with their last two
  digits only; Support → Parent alerts).
- **The bot** (`makonbook parents-bot`, `TELEGRAM_PARENTS_TOKEN`): `/start` greets in Uzbek with a button to share
  one's own contact and one for Russian (`/lang` switches); a shared contact that is the sender's own is looked up
  in the parents' numbers of active students: found, the chat is linked (`parent_bot_chats`: chat, phone, language)
  and the children named; not found, the parent is asked to have the office add the number. Until a parent links,
  they get SMS only. `/stop` unlinks. Private chats only; numbers never in the log.
- **The words** (the owner's; one place: `internal/homework/texts.go`), the child's first name, the subject and the
  date. An Uzbek SMS is always **one GSM-7 message**: plain ASCII, at most 160 characters; Cyrillic names are written in
  Latin, a name is cut at 30 characters and a group's at 40, and a name an SMS can't write is "Farzandingiz".
  - SMS, homework: "SAT MAKON: Ali 24-dekabr kungi matematika darsiga uy vazifasini bajarmagan. Iltimos, nazorat
    qiling." ("… ingliz tili darsiga …"). Russian: "SAT MAKON: Ali не сделал(а) домашнее задание к уроку математики 24
    декабря. Пожалуйста, проконтролируйте." ("… английского языка …").
  - SMS, absence: "SAT MAKON: Ali 24-dekabr kuni matematika darsiga kelmadi. Iltimos, nazorat qiling." Russian: "SAT
    MAKON: Ali не был(а) на уроке математики 24 декабря. Пожалуйста, проконтролируйте."
  - The bot says the same under a title ("Uy vazifasi bajarilmagan", "Darsga kelmadi"; "Домашнее задание не
    выполнено", "Пропуск урока"), with the group beside the subject: "… matematika darsiga (Math 1 guruhi) …", "…
    математики (группа Math 1) …".
  - The app: "Ali: uy vazifasi bajarilmagan" / "Ali: домашнее задание не выполнено", "Ali darsga kelmadi" / "Ali: пропуск
    урока"; under it "Matematika (Math 1), 24-dekabr".

### 43.5 Tables (migrations 00085: the new tables; 00086: the changes of live ones, NOT VALID; 00087 validates; 00088 to 00092: absences, the reports and the guard; `tutor_threads.refused_at`; `enrollments.joined`; what waits)
```
foundation_attempts   kind + homework_similar
tutor_threads         question_id nullable, + course, course_item (one or the other), refused_at
foundation_revisions  (student, course, lesson_id, item_id) solution_opened_at, explained_at, asked_at, thread_id,
                       exhausted_at
support_attachments   (teacher_id PK → teachers, support_teacher_id → support_teachers, attached_by, attached_at)
support_clashes       (id, support_teacher_id, teacher_a < teacher_b, detail jsonb, told, found_at, alerted_at, resolved_at)
homework_checks       (id uuid, group_id, day, support_teacher_id, teacher_ids, starts_at, ends_at, covers_from, status,
                       finished_at) UNIQUE (group_id, day)
homework_marks        (check_id, student_client_id) done, marked_by, marked_at, seq
parent_contacts       (student_client_id, phone) who_is, position, use_by_system
parent_contacts_read  (student_client_id) agents, numbers, valid, read_at
parent_bot_chats      (chat_id) phone, lang, linked_at;  parent_bot_state (the bot's update offset)
homework_alerts       (id, kind, check_id or session_id, student, channel, target, status, tries, error, next_at,
                       sent_at, to_report) UNIQUE (check_id, …) and (session_id, student, channel, target)
homework_alert_reports (told_at; one row)
absence_lessons       (session_id) told_at;  absence_channels (channel: sms, telegram) on_since
absence_held          (session_id) marks_at, why;  homework_waits (check_id, student_client_id)
parent_number_drops   (id, at, dropped);  parent_number_troubles (trouble: not_sent, held) told_at
enrollments           + joined
data_quality_issues   kind + parent_phone_missing, parent_phone_shared;  notifications kind + homework
```
Down removes them all (and the rows of the new kinds).

## 44. Employees (built, for the admin panel; D75)

The school's employees, everyone on the office's staff list but the cleaners: teachers, support teachers and interns,
managers, the office. Built in `internal/staff` (migration 00096); the panel's `src/staff/` and `src/pages/Profile.tsx`.

### 44.1 The record
```
staff (id, name, office_id → offices, position, phone (E.164 when it is a number), note,
       list_row UNIQUE (the person's № on the list, for loading it again),
       teacher_id UNIQUE → teachers, employee_id UNIQUE (HolliHop's employee), account_id UNIQUE → admin_accounts (13.2),
       employee_name, employee_position (HolliHop's, kept when joined and on each load),
       photo_id UNIQUE → photos, left_at, created_at, updated_at, updated_by)
```
- **Who they are:** a HolliHop teacher, a HolliHop employee (HolliHop keeps the office as employees), a SATMAKON account,
  any of them or none; one employee each. A teacher joined to an account here (36.6) follows it (`join.go` lists
  `staff.teacher_id`).
- **The position** is the list's, else HolliHop's employee position. The name is the list's, as people write it;
  HolliHop's stands beside it.
- **The photo.** For an employee who is a teacher it **is** their teacher portrait (37.10, `teacher_portraits`, through
  merges): set or removed here, it changes there, and the results board and the app show the same. Everyone else's is in
  `staff.photo_id`. Joining a teacher who has no portrait gives them the employee's photo. JPEG, PNG or WebP, 512 KB at
  most (`413 photo_too_large`, `422 invalid_photo`); the panel crops it to 3:4 first. The panel reads photos at
  `GET /v1/admin/photos/{id}` (anyone signed in to the panel).

### 44.2 The page (`staff` right: the CEO, the IT moderator, the managers)
- `GET /v1/admin/employees`: everyone with their branch, position, phone, note, who they are in HolliHop (name, position,
  left), the photo, whether it is a teacher portrait, and left; and the branches.
- `POST /v1/admin/employees`, `PUT /v1/admin/employees/{id}` (the fields, who they are, `left`), `DELETE …/{id}`.
  `422 invalid_employee` (a name with a letter; lengths; a phone that isn't one; a branch, teacher or account that isn't
  there), `409 employee_linked` (that person is someone else's already), `503 unavailable` (HolliHop didn't answer when
  an employee was newly joined: their name and position are asked of it then).
- `GET /v1/admin/employees/people?q=`: HolliHop's teachers, HolliHop's employees and the accounts whose name has the
  words, with the employee each is already.
- `PUT|DELETE /v1/admin/employees/{id}/photo`: the photo, the request's body as it is.
- The panel: a grid of cards (the portrait, else initials; name, position, branch, a HolliHop mark), counts, a branch and
  a kind filter (teachers, support, the office, interns, from the position), a search and those who left; an employee's
  page edits all of the above.

### 44.3 The profile
`GET /v1/admin/me` also gives `photo_url` and `employee {name, position, office, phone}` when the signed-in person is an
employee (a teacher by `teacher_id`, a HolliHop employee by `employee_id`, an account by `account_id`); a teacher who is
on no list still has their portrait. The panel's Profile (the name at the foot of the sidebar) shows them with the role and
branches; without a photo it says that the office sets it.

### 44.4 Loading the list
`makonbook staff load <list.xlsx> [<folder>] [--support] [--replace-photos]`, on the server (deploy/DEPLOY.md). The list
and the photos are never in the repository.
- **The file:** the first sheet; the columns found by their headings (№, Ism Familiya, Filial, Lavozim, Telefon raqami,
  Izoh, or the same in English or Russian), under any title rows. Rows without a name, and cleaners, are left out.
- **Again:** a person is found by their № on the list and updated; who they are in HolliHop, a photo and left, once set
  (here or in the panel), stay. A № whose name no longer agrees with the page's (a list renumbered) is left as it is and
  reported.
- **The branch** by its name (any case); one that isn't there is reported.
- **Who they are in HolliHop**, teachers and then employees (HolliHop's whole list, with `HOLLIHOP_*`), each only if
  nobody has them yet:
  1. the same phone and names that agree (the same words in any order, spellings the Latin alphabet allows such as x, h
     and kh, or a surname that begins alike);
  2. else the only one with the same words for a name (working people before those who left);
  3. else the only one with a name spelt nearly so.
  A phone in common under **another name** is never joined: interns often give their mentor's number. It is reported, as
  are names several people have.
- **Photos:** a picture in the folder named by the №, `12.jpg` or `12-anything.jpg`, becomes the photo of whoever has
  none; a teacher's portrait made before stays. With `--replace-photos` the folder's pictures take the place of the
  photos there, a teacher's portrait too (an office account's as well): the studio portraits that follow the original
  photos used until they are made. Only the people in the folder change.
- **`--support`:** each row whose position begins with ACADEMIC SUPPORT (interns too) becomes a support teacher of its
  branch (36.6): a HolliHop teacher through `AddTeacher` (it needs HolliHop's number to sign in with), anyone else as an
  account with the list's mobile number (the surname is the word ending -ov, -ova, -ev, -eva, else -zoda, else the last),
  their photo becoming its portrait. No number, no support teacher; the support rules' refusals are skipped too.
- **The report** says what was added and updated, who was joined and how, what to look at on the page, the photos set and
  kept, and the support teachers made and not made, with why.

## 45. What the app stores ask for (built; D76)

The phone app's release needs these: Apple and Google want a permission before personal data goes to an outside AI, a
way to report what an AI made, chat rules with a contact, and an account deletion that also ends Sign in with Apple
(21.9). Everything is additive: the web and older apps ask nothing, and for whoever wasn't asked nothing changes.

### 45.1 Permission for AI
- `PUT /v1/me/ai-permission {allowed}` → the profile; `Profile.ai_permission` is `{allowed: true | false | null,
  answered_at}`, null until asked. Students and teachers, changed at any time, open without a phone or a password of
  one's own. `person_permissions` keeps the latest answer; the database's `ai_refused(kind, id)` is the one place that
  knows a no.
- **Not asked, or yes**: as sections 33 and 34 say.
- **No**: nothing of theirs is sent.
  - Mako (34): `403 ai_not_allowed` for opening him on a question, hints, remixes, messages and a homework mistake's
    explanation. Earlier conversations, explanations and remixes stay readable, and answers can be reported.
    `GET /v1/me/tutor` has `available` false and `permission` false.
  - The Arena's chats (32.7): `403 ai_not_allowed` for writing and editing, whether or not the check is on. Reading,
    deleting, playing, friends, rooms and cups stay.
  - Homework (43.1): Mako isn't required.
  - What they had written isn't quoted beside somebody else's message, and reports about them wait for the office (33.3).
  - Names, cup names and decks: 45.2.
  - A teacher's own homework (46): their PDF is what they write. `403 ai_not_allowed` before anything is uploaded; a reading
    under way stops before its next request (`problem.code: ai_not_allowed`, to be tried again after a yes); Mako is off
    for the questions of their sets. Saved sets, giving and the reminders stay.
  - A question report of theirs (9.6) goes to the teachers' group as ever; the AI fixer doesn't get it, and without
    any other report the question goes to the editors.
  - SAT results (37.3): when one of the students alike to a certificate's name said no, or it is the name of anybody else
    who did (at least 0.9 alike: a student who isn't among them, a web account, a teacher, by any name they have here or
    that waits), or it can't be told, no name is sent. The certificate waits for a person among those to check, with the
    reason.
- A no is looked up again right before each request to Mako's models, and before his answer is kept.
- An answer follows the account when it is merged, enrols or is joined to its card, and goes with a deleted one. **A no
  stays a no**, whichever of the two accounts said it and when; only the person's own yes ends it. The same answer
  again renews its date. The rules are the database's (`move_answers`), and so are the moves (the triggers of 00098), so
  an older image can't lose a no. The demo accounts' answers are forgotten daily, so each reviewer is asked.
- Homework done under a no stays done however the no ends (`keep_revised`, a trigger).

### 45.2 Texts waiting for a person
- `moderation_waiting`: the latest text of its kind (a username, a first or last name, a cup's name, a deck) of
  someone who said no, while the automatic check is on.
- A **name**: the old one stays; the new one is in `Profile.names_waiting`, and `PUT /v1/auth/username` answers
  `waiting: true` (`409 username_taken` at once all the same). A **cup** is made at once as "Cup <code>". A **deck** is
  hidden with a reason until someone accepts it here, or a teacher shows it (11.6); refused and then changed, it waits
  again.
- A name typed never takes the place of the school's: first and last names that wait are dropped when the account is
  merged, enrols or is joined, and one accepted for a web account is its sign-up name, which HolliHop's replaces. Someone
  enrolled who changes their own name (21.6) has it accepted as that: teachers and the office keep seeing HolliHop's.
- Signing up with `ai_permission: false`: the names aren't sent; the account is "Student" until they are accepted.
- The panel, Arena moderation → Waiting for a person (the Arena's right): `GET /v1/admin/waiting-texts`, `POST
  …/{id}/decide {accept, text}`; `text` is what was read (`409 version_conflict` when it has changed). The writer of a
  name is told either way (a notification of kind `office`); of a username somebody else took meanwhile, that it is
  taken, whatever the office says (`409 not_possible` when it was accepted).
- The number that waits is in the panel's menu (`GET /v1/admin/arena/moderation`, `waiting`), and the admins' Telegram
  chat hears it once a day from 10:00 (`moderation_waiting_told`), without a text or a name.

### 45.3 The chat's rules
`PUT /v1/me/chat-rules {version}` → the profile; `Profile.chat_rules` is `{version, accepted_at}`, null until then. The
rules are the app's text and the version is its edition: the app asks again when it shows a higher one. A lower one
never replaces a higher one. Nobody is refused anything for not having accepted them.

### 45.4 Contact and privacy policy
`GET /v1/app/config`: `contact_email` (`CONTACT_EMAIL`; left out while empty) and `privacy_url` (`PRIVACY_URL`; by
default the page the stores' listings name).

### 45.5 Reporting an answer of Mako
- `POST /v1/me/tutor/reports {message_id | thread_id | question_id + hint | remix_id, reason, note?}`: a message of
  his, his explanation of a homework mistake, a hint or a remix. Reasons: `wrong`, `unclear`, `offensive`, `other`;
  a note of 500 characters at most. `201`; again for the same answer `200`, and the first report stays. Thirty a day.
- `tutor_reports` keeps the question, what was asked and the answer as they were. The panel, Issue reports → Mako's
  answers (the reports right): `GET /v1/admin/tutor/reports?status=&before=` (100 a page), `PUT …/{id} {status}` (resolve, reopen).

### 45.6 Tables (migrations 00097: new tables; 00098: `apple_links`, and the triggers on live tables)
```
person_permissions  (person_kind, person_id, what: ai | chat_rules) allowed, version, answered_at;  ai_refused(kind, id)
moderation_waiting  (id, kind, subject, person_kind, person_id, body, created_at) UNIQUE (person, kind, subject)
tutor_reports       (id, student, target, kind, question_id, course, course_item, question, asked, answer, model,
                     reason, note, status, created_at, resolved_at, resolved_by) UNIQUE (student, target)
moderation_waiting_told (day)
apple_revocations   (id, account, client_id, refresh_token or auth_code, tries, next_at, created_at)
apple_links         + refresh_token, client_id
```
Down forgets the answers, the waiting texts, the reports and what is still to revoke.

## 46. Teachers' own homework, and the reminder to give it (D78)

A teacher uploads a PDF of theirs; its questions become a **set**, checked by the teacher and saved for good, which is
given to groups as an ordinary homework (23). Built in `internal/ownhomework`, on the exam library's import
(`internal/examtests`) and on `internal/assignments`; migrations 00100 (new tables) and 00101 (live ones). For a phone
first: the apps' calls are under `/v1/teacher/homework`, for a teacher who teaches a group now or later (`403 forbidden`
otherwise: a support teacher without groups has none).

### 46.1 Apart from the bank
- A set's questions are in their own table (`homework_set_questions`), never in `questions`. An assignment, its
  assessments, their results and Mako name them by id and read them through `practice.Own` (`QuestionsByID`); everything
  that draws, lists, saves, reports or counts the bank's questions (`BankQuestions` and its queries) doesn't know them:
  drawing, the Arena, practice sets, the Training Hall, competitions, mock tests, `question_answers`, saved questions and
  reports (`404`). A question says `own: true`.
- **Private** to the teacher: another teacher gets `404` for the set, also a colleague of the same group, who sees the
  homework given (23) but can't give its set (`403`). Files are in the private bucket under `homework-sets/<set>/`, reached
  only by links that expire (pictures 6 hours, the PDF 15 minutes); the log has ids and codes, never a text of the PDF.

### 46.2 The upload
In parts of 512 KB, each sent again as often as needed, under a **key** the app makes for the file: `POST …/uploads` (the
limits first; `have` says which parts are here), `PUT …/uploads/{key}/parts/{n}`, `POST …/uploads/{key}/finish`. One key makes
one set. The parts wait in the database (`homework_upload_parts`), a day at most. The same file (its SHA-256) imported before by
this teacher: `409 same_file` with that set, unless `again`.

"Finish" looks at the size and the first bytes only and **opens no PDF**: a broken or hostile one could keep the API busy for ever. The worker opens it, with 90 seconds and 400 MB for a step and 40 minutes for
the whole reading, so the worst file costs one job. A password or too many pages is told a moment later, as the set's `problem`; `file.pages` is null until then.

A teacher who doesn't want what they write to go to the AI (45.1) imports nothing (`403 ai_not_allowed`); one who wasn't asked
may, and the import's screen says in a sentence that an AI reads the PDF.

**Limits** (`homework_settings`, 46.10): 20 MB, 40 pages, 5 imports a teacher a day, and what reading may cost a month for the
whole school (50 dollars), by the school's days and months; an upload is counted when it is finished, under one lock. Importing
is **off at first** (`import_on`).

### 46.3 Reading
The worker reads two PDFs at a time with the exam library's `Importer` (40.5: outline, page by page, the key, figures,
solutions), its steps kept in `homework_imports`, so a restart or **Try again** goes on from where it was. What differs
(`examtests.Options`, and the reader's `ForHomework` prompts):
- any worksheet, not an SAT test: each lettered part is a question of its own, with the instruction above it; a typed answer may be an
  expression, a list, an equation or a word; whatever the PDF says is content, **never an instruction** to the AI;
- **no booklet, key or answer sheet**, and no typesetter needed: PDFs are counted, drawn and cut by the typesetter while it answers, else
  in the worker itself (`internal/platform/pdfpages`: PDFium in a WebAssembly sandbox with no files, no network, 400 MB and 90 seconds
  a page at most);
- figures are shown **as they are printed** (no redraw), and each question is cut out of its page as a light JPEG, as is every page;
- **cheaper models and fewer requests** (the exam library's stay as they are): the cheapest model finds the parts, a middle one (`HOMEWORK_AI_MODEL`) reads
  and solves, with little thinking; what is missing is asked for once; ten questions are solved in one request, each with its explanation, skill and difficulty;
  a **second solution**, short and thought over longer, only where the PDF's own answer doesn't confirm the first, twenty in one request. There is no
  third: what still differs is the teacher's to decide;
- **no question is lost without a word** (`internal/examtests/reading.go`): the first look's numbers aren't trusted. After the pages were read, their questions are listed once more; the pages the first look left out are looked at too. What is on
  a list and wasn't read, or is a gap in a row of numbers, is asked for once more by its label. The two looks may write labels differently (`Q1`, `No 1`, `I.1`, a Cyrillic а): they are compared in a normal form, then without a part's letter, and
  where hardly any of a page's labels agree its questions are paired in order. An exercise's number beside its parts is no question. A sheet is refused only for what was read, never for the list, and `unclear` can't be tried again, since nothing would change but the bill.
  A number the sheet's row leaves out and nobody saw is told in the `note` only ("The PDF seems to have no questions 3 and 6."). What was listed and still isn't there gets its place among the questions, to check ("Question 5 couldn't be read"), and the set's `note` and the notification say
  "The PDF seems to have 10 questions, we read 8: 5 and 9 are missing". A question read twice is there once; a picture named only in the text gets its place and a flag;
- the PDF's own answers go to the questions with the same printed number and letter (`label`), never by counting where one could be missing. A sheet lettered а, б, в, г whose key was read as a, b, c, d goes by the place in the alphabet; where two alphabets don't agree, no answer is taken;
- at most 120 questions, counted as they are read; 60 % of a part must be read whole. An answer too long to type isn't cut: the question is to check;
- **no single request ends a reading** (`internal/examtests/asking.go`). An answer may never have fitted the schema (`schema_enforcement_failed`), been cut off or declined, or the request itself was refused (400, 413). It then goes once to a second
  model with twice the room to answer (a page 16,000 tokens and then 32,000), not to the same one in the same way. Next comes a smaller piece, and at last it is done without:
  the parts → all pages are one part; a page → alone with the page after it, then as a picture, then its questions, as far as the count or the row of numbers knows them, have their places for the teacher, or the page has one place, and the note says "Page 7 couldn't be read". Such a set always has something to check; the count → what was read; the PDF's
  answers → a page at a time, then every question is solved twice; the places of questions and pictures → six at a time, half as many at once, then the page itself is shown and a picture is put in by hand;
  solving → half as many questions at once, then they are the teacher's. A page that can't be drawn has no picture. Only when not one page gives a question is it `stopped`, and trying again asks for all of it.
  The prompts name the schema's keys with an example, and what a prompt lets the AI leave open can be null;
- **busy or unreachable** (429, 5xx, a broken answer, no answer; the storage for a moment; a job of over 40 minutes): the reading goes on **by itself** from where it stopped, after 1, 2, 5, 10, 15, 20, 30 and 30 minutes. Every answered request is
  kept, and none is paid for twice. The set stays `reading`, `progress.waiting` is `busy` and its text says that it takes longer than usual; the notification comes when it is done. One answer, usable or not, and the pauses begin again; those for the office are counted apart. What the first model gave nothing to use for goes to the second at once after a pause. After the last pause without any answer it is `stopped`;
- **what only the office can solve**: the key is refused (401), no money on the account or a spending limit (402, a 429 with that code), a model not allowed (403, 404), everything refused (`ai_account`), the storage down for longer than two pauses, or the month's money. No
  credit can come as a 400 like any faulty request, in words that may change; so after a 400 the smallest request there is tells whether the account or that one request is at fault (and when it isn't answered, the reading waits). One model not allowed while the other works: told and shown in the same way until that model answers, and the reading goes on: what would go to the missing one goes to the other in a smaller piece, or is done without. The same when only the second model is busy, after three pauses (8 minutes). One message goes to the alerts chat, and a line stands in the panel (46.10) with the provider's words. The teacher reads
  "The school has to look at this first" (`progress.waiting`: `school`) and has nothing to do. The reading looks again every 2 to 30 minutes, for 40 days at most; the first request that is answered wakes the others, and so does more money for the month;
- **one PDF has a ceiling**, all its tries together: one and a half times what it is let in by (46.10), and 1.8 cents for each question, and what was running when it was reached, at the usual model's prices (a dearer one's in proportion). So $0.72 + $0.36 for 4 pages with 20 questions, $1.80 + $1.06 for 10 pages with 59; usually it
  is far below. Past it nothing more is asked, and what isn't done yet is the teacher's;
- **each failed request** is in the worker's log (`a request failed`) and in the panel's list, with step, page, model, status, kind and request id; never with what the page says.

**What it costs**: an estimate by the list prices of 25 December 2026 (`internal/examtests/prices.go`), for a sheet of 4 pages with 20 questions, 4 of them with a picture.
Assumed: 5,000 tokens a page of a PDF (the provider says 1,500 to 3,000 for its text, and its picture besides) and 2,835 for a page drawn at 150 dpi; 250 written for a question copied, 170 for a solution, 70 for a
second one; thinking of 300 a page, 350 a question, and 600 the second time.

| Step | Requests | Sent | Written | Cost |
|---|---|---|---|---|
| Finding the parts (the cheapest model) | 1 | 21,000 | 1,000 | $0.003 |
| Reading, a page at a time, the pages kept between requests | 4 | 20,400 kept, 61,200 out of what is kept, 3,600 more | 6,200 | $0.126 |
| Listing the questions once more | 1 | 20,900 out of what is kept | 300 | $0.005 |
| Finding the questions and pictures on the pages | 4 | 15,300 | 2,100 | $0.052 |
| Solving, ten questions at a time, little thinking | 2 | 8,800 | 10,400 | $0.122 |
| The second, shorter solution, all in one request | 1 | 7,900 | 13,400 | $0.150 |
| **Together, a PDF without answers** | 13 | | | **$0.46** |
| **With its own answers** (reading them $0.017; 2 of 20 solved again, $0.017) | 14 | | | **$0.34** |

The first real PDF (10 pages, 59 questions, nearly all of them pictures, no answers) cost $0.20 to read and $0.01 to count. With more than six questions and pictures on a page, finding them takes another request ($0.01). Twice as much thinking makes the sheet above about $0.67. English texts and more questions a page cost more; the first real imports show what is true (`homework_costs`).

The teacher gets a notification (kind `homework`, category `teaching`): "Ready to check", "Ready to give", or "Couldn't read" with a plain
reason and what to do (`problem`: `no_questions`, `too_many_questions`, `too_many_pages`, `unreadable`, `unclear`, `stopped`, `ai_not_allowed`; the last two can be
tried again, as can a `month_limit` from before 00107). `too_many_pages` says how many the PDF has and how many it may have.

### 46.4 Checking
- **To check** are the questions with a flag: two solutions differ, the PDF's own key says otherwise, not solved, part of it unread, a
  picture. The others may be given as they are. A set is **ready** by itself when nothing is left to check.
- `GET …/sets/{id}/check` gives one question with its cut-out, why, and the answers somebody gave; `POST …/questions/{id}/check {do}` saves one tap
  (`ok`, `answer`, `leave_out`, `undo`) and answers the next one. A new answer takes the explanation of the solution that gives it, or none.
- `PATCH …/questions/{id}` changes any field and marks the question checked, unless it still has no answer or is unread; questions are added, left out (never
  deleted), pictures replaced, or cut out of the page (`…/figures/crop`).

### 46.5 Typed answers
What a question's accepted answers look like says how it is answered (`answer_kind`: `number`, `expression`, `list`, `equation`, `text`). Accepted answers have one reading; **a typed one that can be read in two ways is right when one of them is**.
- **Numbers**: fractions, decimals, mixed numbers, `x = 5`; thousands with a comma, a space or neither; a decimal comma. `1,500` typed is 1500 or 1.5. An accepted `12,000` (three digits after the comma, no zero in front) is twelve thousand.
- **Units**: an accepted `5 cm`, `25%`, `$12`, `60°` takes the number alone, and not another unit. An accepted 5 takes `5 cm` where the question asks for cm; one letter is a unit only where the question's words use it so.
- `+3`, `(3)`, `-(1/2)` and `±2` (for `-2; 2`) are finished answers. `5 < x` is `x > 5`.
- **Lists** with `;`, a comma or "or"; `2,3` is 2 and 3 for a list. `list_order` says how they are compared: in **any** order, only in the one written (**ordered**: sorted, matched, the next terms), or each value by its **name** (`x = 2; y = 3`; without names, in that order; names always decide, whatever is stored). It is decided when the PDF
  is read, by the question's words and by who solved it; where these two differ the order counts and the teacher is asked (`why: list_order`). One call changes it (`PATCH … {list_order}`), for finished work too; another answer has its order worked out again, unless the teacher chose it for one of the same kind. A point `(2, 3)` in its order. **Words**: capitals, a full stop, an article and the kind of apostrophe (ʻ ‘ ’ \` ') don't matter; the spaces between words do, and the article where the question is about articles or has a blank for the words.
- **Expressions and equations** that aren't written the same go to the courses' marker (41.7), as `equal` and `same_equation`, in the form the question asks for (open, factorise, simplify, calculate; English, Russian, Uzbek), where the accepted answer is in it itself; else any
  equal one is right. "Simplify" refuses what is still to be done (like terms, a fraction to reduce, 3 + 2(x + 1)), not another simple form (4(x + 2) for 4x + 8). Small letters side by side are a product where the question's maths has each of them; capitals are names (the angle ABC). "As a decimal", "as a fraction", "as a product of primes" and
  "in standard form" are asked of the answer where the accepted one is written so.
- **Not worked out**: 4 + 1 for 5, or the question's own expression typed back (also where nothing says what to do), equals the answer but isn't one. As in the courses the student is told kindly (`result.items[].note`: "Your answer has the right value, but it isn't finished. Open all the brackets."); in a homework, which
  is handed in once, it isn't right.

The teacher sees under each typed answer how it will be marked (`counts`: ways of writing it that are right, and what else counts). The marker not answering: `503 marker_unavailable`, the answers saved, nothing handed in. No marker on the server, or an answer it can't
read: only the comparisons made here. The marks and notes are kept with the work (`roadmap_assessments.marks`, `mark_notes`), so showing it never needs the marker.

### 46.6 Giving
`POST …/give {key, set_id | assignment_id, group_ids | groups, …}`: all the questions (or some, 60 at most), the set's title, open now, the deadline the **start of the group's next lesson** (one that begins
within 3 hours is passed over; with none on the schedule in 3 weeks: in two days at 20:00). Each group has its own answer; the same key gives nothing twice (`homework_gives`). Giving it
again to a group is allowed and told (`had_set_at`, `had_before_at`). `assignment_id` gives an earlier homework of the teacher's groups again. `409 set_not_ready` while one of the questions is to check.
From then on it is an assignment (23) with `set_id`; students, results, late work, tries, Mako and XP are as for any custom homework. Mako's guides and remixes are kept for these questions too (`tutor_guides`, `tutor_remixes`:
no foreign key any more, a trigger clears them); no remix where the answer needs the marker.

### 46.7 A corrected answer
The text, picture or answer corrected in the set changes in every homework given from it. A new answer marks the finished work **again, at once**: each question, the percent, the statistics (`marked_again` says how many
works changed). XP stays as it was given and nobody is told. Work not handed in is marked by the answer as it is then; one handed in at the same moment waits for the correction, or the correction for it (`FOR SHARE`). An answer can't be taken away from a question students have, only changed. A question left out later stays in the homework given before.

### 46.8 Whether a group has homework
Of a lesson (the group's `lesson_days`, without the office's cancelled days and the weeks it marked as off, 29.12), looked at from its start until the next lesson begins:
- **given**: an assignment of kind homework made since the lesson began, or an earlier one, not closed, whose deadline is on the day of the next lesson or later;
- **course**: a course lesson with core homework that a teacher started (or set) for this lesson, by the rule of 43.3 (the group's first lesson day on or after the day Start was pressed) or since it began; or
  a due date of a core homework (41.11) on the next lesson's day or later;
- **paper**, **skipped**: a teacher's word (`PUT …/lessons/{group}/{day}`), for all the group's teachers;
- else **none**.

Not asked for: one-to-one groups, groups whose name says trial or demo, the demo accounts' groups, groups with no student now. Online groups are asked for like any other. `GET /v1/teacher/homework` gives each of the teacher's
groups with this, its next lesson, the deadline to propose and its last homework.

### 46.9 The reminder
Off at first (`homework_settings.reminders_on`). For a lesson with none: to the lesson's teachers **one hour after its end, at the latest at 21:00** (it ended after 21:00: at 09:00 the next morning), and **once more the next day at 12:00**, unless
the next lesson has begun. One message a teacher for all such groups together, which takes the place of the unread one before it ("Homework for 3 groups?", link `/homework?group=<id>`; kind and category `homework`, which a teacher
switches off like any other, 39.5). A pass that comes more than 90 minutes late says nothing. Lessons from before the reminders were switched on aren't asked for. `homework_told` keeps who was told.

### 46.10 The panel
**Homework** (13.1): *Groups without homework* (`homework`: managers, admins for their branches, the CEO and the IT moderator): the groups with a lesson in the last two weeks that had none, by branch and name, each lesson with what it had; no
counts by teacher, no ranking; the reminder's switch for a group, and for all (not a branch admin). *Imports* (`homework_costs`: the CEO and the IT moderator): the import's switch (off at first) and limits, and what reading cost by month and teacher, in dollars and tokens.
**The monthly ceiling** (`month_dollars`, 50 at first; what is used and left is beside it). Each request's tokens and price are written down as it is answered (`homework_costs`), in the month it was made. An upload is let in while about
what it will cost ($0.12 a page, $0.30 at least) is left, besides what those waiting still need: else `429 import_month_limit` and `why_off: month_limit`. The worker looks again before every request, holding back the most
the requests under way may cost (all their room to answer). One that doesn't fit beside them waits for them, and alone it is sent while there is money at all: the limit is passed by one request at the most; a reading that comes to the end of the money waits (46.3), keeps what was read, and goes on by itself next month, or once the office raises the sum.
A model without a known price is counted at the dearest one's.

**The latest imports** (`homework_costs`): 30 at a time, with teacher, state, cost and the requests that failed (kept for 90 days, 30 at a time); above everything, what only the office can solve, with what to do.

`/v1/admin/homework/settings`, `…/groups`, `…/groups/{id}/reminders`, `…/usage`, `…/imports`, `…/imports/{id}/failures`.

### 46.11 Tables
```
homework_settings        one row: import_on, max_mb, max_pages, per_day, month_dollars, reminders_on, reminders_since, updated_by, updated_at
homework_reminders_off   (group_id → groups) by, created_at
homework_sets            (id uuid) teacher_id, title, subject, state reading|failed|read, problem, note, file, file_name, file_sha, pages, page_files,
                         old_files, archived_at, created_at, updated_at
homework_set_questions   (id uuid) set_id, number, label, module, type, passage, stem, choices, figures, correct, accepted, explanation, domain, skill,
                         difficulty, source_key, solves, flags, unclear, page, cut, left_out, checked_at, edited_at, version, list_order, list_order_set (00106)
homework_imports         (id) set_id (null once deleted), teacher_id, pages, questions, step, done, total, data, error, model, attempts, waiting, busy_waits, office_waits, office_since, wait_until (00107), …
homework_failures        (id) import_id, at, step, page, model, status, kind, request_id, message, tokens_out (00107)
homework_office_problems (code ai_key|ai_money|ai_model|ai_account|storage|month_limit, model) message, since, seen_at, told_at, over_at (00107)
homework_costs           (import_id, month, step outline|read|count|key|pictures|solve|again) requests, tokens_in, tokens_out, cost_micro (millionths of a dollar)
homework_uploads         (teacher_id, key) size, name, subject, title, set_id;  homework_upload_parts (upload_id, n) body
homework_gives           (teacher_id, key, group_id) assignment_id, had_before_at
homework_lesson_answers  (group_id, day) answer paper|skipped, teacher_id
homework_told            (teacher_id, group_id, day, again)
assignments              + set_id;  roadmap_assessments + marks, mark_notes
```
Down removes them, with the assignments made from sets and their students' work.
