# Deploying makonbook-api to the VPS

Target: `https://api.makonbook.uz`, on the existing VPS (188.245.175.83) next
to the Django site, sat-makon.uz and school28.

```
internet ─► makonbook-nginx (:80/:443, TLS)  ─► makonbook-api:8080         (serve)
                                                makonbook-api-worker        (HolliHop sync)
                         sat_makon_network  ─► db (Postgres 16): database makonbook_api,
                                                role makonbook_api (not a superuser)
```

Run every command as root on the VPS unless it says otherwise. Steps 0–7 are
the first deploy; later releases only need "Updating".

---

## 0. Server state this guide assumes

Done during the October 2026 server clean-up:

- The shared Postgres runs from its own Compose project, `/opt/sat-makon/postgres`
  (container `db`, data volume `leaderboard_pgdata` — the name is historical),
  published on `127.0.0.1:5432` only. **Never** `docker compose down -v` there,
  never `docker volume prune`: the volume holds every app's database.
- The `postgres` superuser has a new random password (the old one had been
  under brute-force attack while the port was open).
- The leaderboard project and its `satmakon` database were removed.

Still recommended: a Hetzner Cloud Firewall allowing inbound TCP 22, 80, 443 only.

## 1. DNS

At Eskiz add an **A** record: `api.makonbook.uz` → `188.245.175.83`, TTL 3600.
Wait until the VPS sees it:

```bash
getent hosts api.makonbook.uz      # must print 188.245.175.83
```

## 2. Database and role

```bash
DB_PASSWORD=$(openssl rand -hex 24)
docker exec -i db psql -U postgres -v ON_ERROR_STOP=1 -v pw="$DB_PASSWORD" <<'SQL'
CREATE ROLE makonbook_api LOGIN PASSWORD :'pw';
CREATE DATABASE makonbook_api OWNER makonbook_api;
REVOKE ALL ON DATABASE makonbook_api FROM PUBLIC;
-- Django's database: no more "any role may connect". Django logs in as
-- postgres (superuser) and is unaffected.
REVOKE CONNECT ON DATABASE makonbook FROM PUBLIC;
SQL
echo "DATABASE_URL=postgres://makonbook_api:$DB_PASSWORD@db:5432/makonbook_api?sslmode=disable"
```

Keep the printed `DATABASE_URL` for step 3. The password is generated on the
server and never needs to leave it.

## 3. Files

```bash
mkdir -p /opt/makonbook-api && cd /opt/makonbook-api
```

Copy `deploy/docker-compose.yml` and `deploy/backup-postgres.sh` from this repo
into that directory — from your computer, in a checkout of the repo:

```bash
scp deploy/docker-compose.yml deploy/backup-postgres.sh root@makonbook.uz:/opt/makonbook-api/
```

Then on the VPS create `.env` from `deploy/env.production.example`:

```bash
cd /opt/makonbook-api
nano .env            # paste the template, fill DATABASE_URL (step 2) and HOLLIHOP_AUTHKEY
chmod 600 .env
docker compose config --quiet && echo compose OK
```

## 4. nginx and the certificate

The edge config is the single file `/opt/sat-makon/makonbook/nginx/default.conf`,
bind-mounted into `makonbook-nginx`.

> **Append, don't rewrite.** A single-file bind mount keeps pointing at the old
> file if an editor saves by replacing it (vim does; `cat >>` and nano don't),
> and nginx then silently keeps the old config. After every change, check what
> the container sees: `docker exec makonbook-nginx tail -5 /etc/nginx/conf.d/default.conf`.
>
> If `default.conf` is versioned in the Django repo, commit the same blocks
> there too, or the next Django deploy will drop them.

**4a. HTTP block.** Append PART 1 of `deploy/nginx-api.conf` (the `listen 80`
server block) to `default.conf`, then:

```bash
docker exec makonbook-nginx nginx -t && docker exec makonbook-nginx nginx -s reload
curl -sI http://api.makonbook.uz/ | head -1        # expect 301
```

**4b. Certificate** — a separate lineage, so the existing makonbook.uz
certificate is not touched:

```bash
cd /opt/sat-makon/makonbook
# The server has more than one Let's Encrypt account; use the one that renews makonbook.uz.
ACCOUNT=$(docker exec makonbook-nginx grep -h '^account' /etc/letsencrypt/renewal/makonbook.uz.conf | awk -F'= *' '{print $2}')
docker compose run --rm --entrypoint certbot certbot certonly \
  --webroot -w /var/www/certbot -d api.makonbook.uz \
  --account "$ACCOUNT" --non-interactive --agree-tos
```

The certbot container's 12-hourly `certbot renew` renews it with the others,
and nginx reloads every 6 hours.

**4c. HTTPS block.** Append PART 2 (the `listen 443` server block), then:

```bash
docker exec makonbook-nginx nginx -t && docker exec makonbook-nginx nginx -s reload
```

Until step 6, `https://api.makonbook.uz` answers 502 — expected.

## 5. Image

The GitHub workflow `.github/workflows/docker.yml` builds
`nazacd/makonbook-api` on every push to `main`. One-time setup in the GitHub
repo → Settings → Secrets and variables → Actions:

- `DOCKERHUB_USERNAME` — `nazacd`
- `DOCKERHUB_TOKEN` — Docker Hub → Account settings → Personal access tokens,
  read/write

After the merge to `main`, the Actions tab shows the build; it pushes
`:latest` and `:sha-<commit>`.

## 6. Start

```bash
cd /opt/makonbook-api
docker compose pull
docker compose run --rm api migrate up         # creates the tables
docker compose run --rm api sync full          # first HolliHop sync (~1 min), prints a summary
docker compose up -d
docker compose ps                              # api: healthy, worker: running
curl -s https://api.makonbook.uz/readyz        # {"status":"ok"}
curl -s https://api.makonbook.uz/v1/app/config
```

Check the sync summary: about 1 060 active students, 48 teachers, and the
phone issues admins already know about. Then `docker compose logs -f worker`
should show an incremental run every 15 minutes.

## 7. Backups

```bash
chmod 700 /opt/makonbook-api/backup-postgres.sh
/opt/makonbook-api/backup-postgres.sh            # first run by hand
ls -lh /opt/backups/postgres
crontab -e
# add:  30 2 * * * /opt/makonbook-api/backup-postgres.sh >> /var/log/pg-backup.log 2>&1
```

This backs up **every** database in `db` (Django's too — there were no backups
before). The copies are on the same disk; copy `/opt/backups/postgres` off the
server as well (Hetzner Storage Box + rsync is the cheap option).

Restore one database (example):
`docker exec -i db pg_restore -U postgres --clean --if-exists -d makonbook_api < /opt/backups/postgres/makonbook_api-<stamp>.dump`

---

## Updating

```bash
cd /opt/makonbook-api
docker compose pull
docker compose run --rm api migrate up
docker compose up -d
```

`serve` and `worker` refuse to start while migrations are pending, so a
forgotten `migrate up` shows up immediately as containers restarting.

**Pin a version** instead of `latest`: set `API_IMAGE=nazacd/makonbook-api:sha-<commit>`
in `.env`. **Roll back:** set the previous sha and `docker compose up -d`
(migrations only ever add; an older image runs fine on a newer schema unless
the release notes say otherwise). One exception: images from before migration
00038 (assignments) can't read custom homework (a roadmap assessment without a
lesson). To go back past it, run `migrate down` with the newer image first: it
deletes the assignments, their notifications and custom homework.

## Attendance write-back to HolliHop

The worker sends finished attendance to HolliHop (`SetStudentPasses`). It is
**off** until one real lesson has been checked with an admin watching
HolliHop: with `HOLLIHOP_WRITE_ENABLED=false` (the default) it only records
what it would send. What it would have sent:

```bash
docker compose logs worker | grep "would_send"
docker exec db psql -U postgres -d makonbook_api -c \
  "SELECT status, count(*) FROM hollihop_outbox GROUP BY status;"
```

**"HolliHop refused the API key"** in a sync alert: HolliHop no longer accepts
`HOLLIHOP_AUTHKEY` (regenerated, revoked or expired, or its HolliHop user was
changed); signing in to HolliHop's website still works, because a browser uses
a person's login, not the key. Ask SATMAKON's HolliHop administrator for the
current API key, replace it in `.env` and `docker compose up -d`. Until then the
apps run on the last good sync.

Going live: set `HOLLIHOP_WRITE_ENABLED=true` in `.env`, `docker compose up -d`.
Only lessons finished from then on are sent (earlier ones stay `dry_run`).
Rows HolliHop refuses because an admin set the day by hand end as
`set_manually` — the admin's entry stands. If absences turn out unbilled in
HolliHop, also set `HOLLIHOP_ABSENT_PAYABLE=true`.

To stop writing at once: `HOLLIHOP_WRITE_ENABLED=false`, `docker compose up -d`.

## Admin panel (admin.makonbook.uz)

The panel is built into the API image; the API serves it on the host named
in `ADMIN_HOST`, together with `/v1/admin/*`. Once:

1. **DNS:** an `A` record `admin.makonbook.uz` → the VPS's IP (same as
   `api.makonbook.uz`). Wait until `dig +short admin.makonbook.uz` shows it.
2. **nginx and certificate:** as in step 4, with `deploy/nginx-admin.conf`
   and `-d admin.makonbook.uz`: append PART 1, reload, issue the
   certificate, append PART 2, reload. Check with
   `curl -sI http://admin.makonbook.uz/ | head -1` (301) after PART 1.
3. **Settings:** add `ADMIN_HOST=admin.makonbook.uz` to `.env`, then
   `docker compose up -d`.
4. Open https://admin.makonbook.uz and sign in with a HolliHop login that has
   access (below).

`curl -s https://admin.makonbook.uz/v1/admin/me` answers 401 (not signed in),
and only the admin API is reachable on this host.

## Admin panel access

Admins sign in with their **HolliHop login and password** (HolliHop checks
them; MakonBook stores neither). Who may sign in, and as what, is our own list:
HolliHop has no roles. Each person has one **role** (spec 13.1): **ceo**,
**it** (IT moderator), **manager**, **admin**, **methodist** or **examiner**.
Only an admin is limited to branches.

```bash
docker compose run --rm api admin find Nodira          # HolliHop staff → employee id
docker compose run --rm api admin offices              # branch ids and names
docker compose run --rm api admin grant employee 123 --role ceo
docker compose run --rm api admin grant employee 124 --role it
docker compose run --rm api admin grant employee 456 --role admin --offices NOVZA,MINOR
docker compose run --rm api admin grant teacher 789 --role methodist
docker compose run --rm api admin list
docker compose run --rm api admin revoke employee 456  # their sessions end at once
```

**The CEO and the IT moderator are made only here, with these commands**: the
panel can't make, change or remove either (not even yourself). Once one of
them can sign in, managers, admins, methodists and examiners are given in the
panel (Admins → Give access); a manager can give admins, methodists and
examiners. The commands refuse to remove or change the last CEO or IT
moderator. Every change, here or in the panel, is in Admins → History.
`grant` again with other options changes someone's access. A fired employee
or teacher is refused at sign-in even while still on the list.

**Someone HolliHop doesn't list** gets a SATMAKON account (spec 13.2): a
username and a password they choose through a one-time link (48 hours). In the
panel: Admins → Give access → New SATMAKON account. On the server, for any role
(the only way for a CEO or an IT moderator account):

```bash
docker compose run --rm api admin account create madina.k "Madina Karimova" --role examiner
docker compose run --rm api admin account create aziz.t "Aziz Toshev" --role admin --offices NOVZA
docker compose run --rm api admin account link madina.k   # a new link: a forgotten password
docker compose run --rm api admin grant account 3 --role manager
docker compose run --rm api admin revoke account 3        # deletes the account
```

The link printed is `https://$ADMIN_HOST/setup#…`: send it to that person
alone. They sign in with "SATMAKON account" and the username.

Check a sign-in (needs `jq`: `apt install jq`; the `X-MakonBook-Admin` header is required; type the
password at the prompt, don't put it in shell history):

```bash
read -rp "HolliHop login: " L; read -rsp "Password: " P; echo
curl -s -c /tmp/mb -H 'X-MakonBook-Admin: 1' -H 'Content-Type: application/json' \
  -d "$(jq -n --arg l "$L" --arg p "$P" '{login:$l,password:$p}')" \
  https://api.makonbook.uz/v1/admin/login; unset P; echo
curl -s -b /tmp/mb https://api.makonbook.uz/v1/admin/me; rm -f /tmp/mb
```

### Roles, SATMAKON accounts and the examiners (migrations 00070 to 00072)

`migrate up` gives everyone on the list a role: a **super admin becomes IT
moderator** (and sees every branch), a **branch admin stays admin** with the
same branches (one who was also an editor stays admin and no longer edits
practice tests), and an **editor becomes methodist**. Nobody is CEO yet, and
nobody signs out. Then make the CEO and check the list:

```bash
docker compose run --rm api admin find <name>
docker compose run --rm api admin grant employee <id> --role ceo
docker compose run --rm api admin list
```

Managers and examiners are new: give them in the panel. Migrating down deletes
managers and examiners, and makes the CEO and IT moderators super admins again.
00071 adds SATMAKON accounts (above); nothing to run. Migrating it down
deletes them.

00072 goes with the examiners' workspace: the exam papers are typed in the
admin panel by examiners (or the CEO and IT moderators), no longer by teachers
in the web app, so it deletes the teachers' old exam notifications. Give the
examiners their role before the next exam is over. Deploy the web app's
version without the teachers' exam pages together with the API: the old one
would ask for routes that are gone. Migrating it down changes nothing.

## Practice tests: loading reviewed tests

Reviewed tests live in the private repository `nazacd/makonbook-questionbank`,
one folder per test. The server reads them from a read-only checkout. Once:

```bash
ssh-keygen -t ed25519 -f ~/.ssh/questionbank -N "" -C "makonbook server"
cat ~/.ssh/questionbank.pub
```

On GitHub, open the repository's **Settings → Deploy keys → Add deploy key**,
paste that key, and leave "Allow write access" **off**. Then:

```bash
GIT_SSH_COMMAND="ssh -i ~/.ssh/questionbank" \
  git clone git@github.com:nazacd/makonbook-questionbank.git /opt/makonbook-questionbank
```

Each time new tests have been reviewed, run `deploy/import-practice.sh`
(copy it once: `scp deploy/import-practice.sh root@makonbook.uz:/opt/makonbook-api/`,
then `chmod 700 /opt/makonbook-api/import-practice.sh`). It does:

```bash
GIT_SSH_COMMAND="ssh -i ~/.ssh/questionbank" git -C /opt/makonbook-questionbank pull
docker compose run --rm -v /opt/makonbook-questionbank:/questionbank:ro api practice import /questionbank
docker compose run --rm api practice list
```

To load new tests every night instead, add to `crontab -e`:
`15 4 * * * /opt/makonbook-api/import-practice.sh >> /var/log/practice-import.log 2>&1`

`practice import` loads the tests that aren't loaded yet and skips the rest.
Questions the AI review rated green are approved as they load; if the review
proposed a small fix for one (a typo, a missing word), the import applies it
as a version of its own ("Fixed by the AI review" in the question's history).
When the fix step has run on tests already loaded, `practice import` adds the
fixes to them ("already loaded; N AI reviews updated") and uploads the figures
it redrew (`figures/` in the questionbank) to MakonBook's bucket, so it needs
the `R2_UPLOADS_*` settings.
Editors then work on them in the admin panel (Practice tests). To show the
questions' figures and the bank's original screenshots there, set the `R2_*`
variables in `.env` (see `env.production.example`; a **read-only** R2 token)
and `docker compose up -d`.

Images editors upload go to **MakonBook's own R2 bucket**, never SAT MAKON's.
Once, in Cloudflare: **R2 → Create bucket** (e.g. `makonbook`, private), then
**Manage R2 API Tokens → Create API token** with **Object Read & Write**,
applied to that bucket only. Put it in `.env` as `R2_UPLOADS_BUCKET`,
`R2_UPLOADS_ACCESS_KEY_ID` and `R2_UPLOADS_SECRET_ACCESS_KEY` (same account, so
the endpoint is `R2_ENDPOINT_URL`) and `docker compose up -d`. Without them the
upload button answers "image uploads aren't set up on the server".
A test in the pilot's old format (DAY1) is refused until its review is re-run.
Every test stays locked until a teacher has approved all its questions.

**Approving the yellow questions in bulk.** Yellow questions normally wait
for an editor or the teachers' group. Once the fix step has run on a test,
`practice approve-yellow` does what the group does for the yellow questions
nobody has touched yet: it applies the fix step's fix and approves. It takes
only fixes that are safe unseen: the same in every review of the question, no
person asked for, nothing invented and no figure redrawn, the answer kept,
and the editor's checks passed. Everything else stays in review, and red
questions are never touched. Each fix is a version of its own ("Fixed by the
AI review"; approved by "the bulk approval of yellow fixes"), so an editor
can see and undo it. First see what it would do (all tests, or name some):

```bash
docker compose run --rm api practice approve-yellow DAY3 DAY4
```

then do it:

```bash
docker compose run --rm api practice approve-yellow --apply DAY3 DAY4
```

It lists each question left for an editor with the reason and its admin link.
Tests whose questions are now all approved are published within 5 minutes.

**Questions written outside the AI review** (a teacher's, or drafts written
for teachers to check, e.g. for a skill the roadmaps need and the bank lacks)
are added from a file with one JSON object per line: `subject`, `type` (`mcq`
or `grid_in`), an optional `passage`, `stem`, `choices` and `correct` (or
`accepted`), `explanation`, `domain`, `skill` (spelled as in the editor's
list) and `difficulty`; no figures. The file is test content: like the
curriculum, it is never committed. Give it to uid 65532 and load it:

```bash
docker compose run --rm -v /opt/drafts:/drafts:ro api practice add /drafts/questions.jsonl
```

Every line is checked as an editor's save is, and nothing is stored unless all
pass. The questions wait **in review** (Questions to fix, at the end of the
list; "Added as a draft" in their history) until an editor approves them; the
command prints each one's admin link. Questions already stored are skipped, so
loading a file twice is harmless. Once approved, the roadmaps' level checks
and homework draw them at once (`curriculum coverage` shows the new counts).

**Publishing to students.** The `worker` publishes every test whose questions
are all approved, within 5 minutes ("practice: published a test" in its log):
it builds the test's package (a numbered version that never changes), copies
its images into MakonBook's bucket under `p/img/`, and the apps download both
(the images through links the API signs, valid for 6 hours, straight from R2).
A later edit makes a new version once the test is approved again; until then
students keep the last one. It needs both `R2_*` (to read the bank's images)
and `R2_UPLOADS_*`. To publish at once: `docker compose run --rm api practice
publish`. `practice list` shows `OPEN v2` for a test students have.

## The Foundation course

The Foundation course (spec 41) comes from SAT MAKON's **private** curriculum
repository, `nazacd/satmakon-curriculum`. Like the question bank, it is never
committed here: the server keeps a read-only checkout, makes the course package
from it, and the API loads the package.

Once, on the server:

```bash
ssh-keygen -t ed25519 -N "" -C "makonbook curriculum" -f /root/.ssh/curriculum
cat /root/.ssh/curriculum.pub     # add it to nazacd/satmakon-curriculum as a read-only deploy key
GIT_SSH_COMMAND="ssh -i /root/.ssh/curriculum" git clone git@github.com:nazacd/satmakon-curriculum.git /opt/satmakon-curriculum
chmod 700 /opt/satmakon-curriculum
```

The package is made with the server's own `python3` (the exporter needs nothing
but Python 3 and git). Then, after `migrate up` has applied 00076:

```bash
/opt/makonbook-api/deploy/import-foundation.sh                     # lessons marked final
MIN_STATUS=review /opt/makonbook-api/deploy/import-foundation.sh   # staging: lessons in review too
docker compose run --rm api foundation status                       # the versions, the live one first
```

The import checks the whole package first and stores nothing unless all of it
passes. A changed package becomes a new version, live at once; the same package
again changes nothing. Students and teachers see the course only while the API
runs with `FOUNDATION_V2=true` in `.env` (then `docker compose up -d`).

### The marker

Students type maths answers in the course's practice (spec 41.7); the **marker**
marks them: a small Python and SymPy service whose code lives in the private
curriculum repository (`tools/marker`, its README). Its image is **built on the
server** from the checkout above and never pushed to a registry. It runs on the
internal `mark` network (no internet), reached only by the API at
`http://satmakon-marker:8000` (compose sets `FOUNDATION_MARKER_URL`), as user
nobody, read-only, with 300 MB of memory.

Once (after `migrate up` has applied 00077):

```bash
# from the checkout's root: the marker shares files of tools/ with the curriculum's checks
docker build -f /opt/satmakon-curriculum/tools/marker/Dockerfile -t satmakon-marker:latest /opt/satmakon-curriculum
echo COMPOSE_PROFILES=marker >> /opt/makonbook-api/.env   # compose starts the marker from now on
cd /opt/makonbook-api && docker compose up -d
docker compose ps marker      # "healthy" once /health answers (asked every 30 seconds)
```

**After each pull of the curriculum** the image must be built again, since the
marker's code and the course move together: run the import as
`BUILD_MARKER=1 /opt/makonbook-api/deploy/import-foundation.sh`, which rebuilds
the image and restarts the marker before it loads the package.

Without the marker (not built yet, stopped, or slow) the course still works:
plain numbers are marked by the API itself, and anything else answers
`503 marker_unavailable`; what the student typed is kept and they can try again.
The API keeps the last 20,000 marks in memory, so a restart of the marker is
hardly felt.

## Roadmaps: loading the curriculum

The roadmaps (spec 22) are built on SAT MAKON's curriculum: one JSON file per
course (`math-foundation.json` … `english-advanced.json`). It is SAT MAKON's own
material, so it is **never committed**; copy the files to the server instead:

```bash
ssh root@makonbook.uz 'mkdir -p /opt/curriculum && chmod 700 /opt/curriculum'
scp math-*.json english-*.json root@makonbook.uz:/opt/curriculum/
ssh root@makonbook.uz 'chown -R 65532:65532 /opt/curriculum'
```

The container runs as distroless's nonroot user (uid 65532), so the folder
belongs to it: root and the import can read the files, nobody else can.

Then, in `/opt/makonbook-api` (after `migrate up` has applied 00036 and 00037):

```bash
docker compose run --rm -v /opt/curriculum:/curriculum:ro api curriculum import /curriculum
```

The import checks every file first and stores nothing unless all of them pass
(it lists the problems otherwise). Each course that changed becomes a new
version, live at once; students keep their progress (it is kept by lesson id).
It then prints the coverage report: for each level check and homework set, the
approved questions at each difficulty (`have/want`), with `SHORT` where the bank
can't fill it as asked (students then get questions of a neighbouring
difficulty, or fewer). `curriculum coverage` prints it again at any time, e.g.
after more questions are approved. Run the import again whenever the files change.

**University logos.** The stops show their university's logo, used with the
universities' permission. Logos are trademarks, so they are **never committed**
either: they go in `/opt/curriculum/logos/`, one file per university, named by
its slug with `.svg`, `.png` or `.webp` (at most 1 MB; the import checks the
bytes, not the name). An SVG must be UTF-8: one whose first line declares
another encoding (`encoding="iso-8859-1"`, as some editors save) is skipped as
not a valid SVG; change the declaration to `encoding="UTF-8"` if the file
has only plain ASCII text, or re-save it as UTF-8. To see which file names are wanted:

```bash
docker compose run --rm api curriculum logos
```

Copy the files, give them to uid 65532 like the JSON, and import again:

```bash
ssh root@makonbook.uz 'mkdir -p /opt/curriculum/logos'
scp logos/*.svg logos/*.png root@makonbook.uz:/opt/curriculum/logos/
ssh root@makonbook.uz 'chown -R 65532:65532 /opt/curriculum'
docker compose run --rm -v /opt/curriculum:/curriculum:ro api curriculum import /curriculum
```

The import prints the logos loaded, unchanged and skipped (with the reason: an
unknown name, not a valid SVG/PNG/WebP, over 1 MB, a second file for one
university) and the universities still without one. A changed file replaces
the stored logo; students' browsers fetch the new one at once (its URL changes).

The Foundation course's map (spec 41.3) uses these logos too: `curriculum logos`
lists its stops after the roadmaps' (once the course is imported), and the
import takes their files. A stop whose name differs from an older course's
("The University of Tokyo", "KAIST") finds that course's file; a stop with no
file here shows the universities' logo of the same university (below), if it
has one.

## Universities (onboarding's dream university)

The universities the onboarding's globe shows (spec 24) live in the private
repository `nazacd/makonbook-universities`: `data/` (the list, the records
collected so far, the countries) and `logos/`. The server reads a read-only
checkout, like the question bank's. Once, a deploy key of its own (GitHub
allows a key on one repository only):

```bash
ssh-keygen -t ed25519 -f ~/.ssh/universities -N "" -C "makonbook server"
cat ~/.ssh/universities.pub
```

On GitHub: **makonbook-universities → Settings → Deploy keys → Add deploy
key**, paste it, "Allow write access" **off**. Then:

```bash
GIT_SSH_COMMAND="ssh -i ~/.ssh/universities" \
  git clone git@github.com:nazacd/makonbook-universities.git /opt/makonbook-universities
```

After `migrate up` has applied 00040, and each time the data changes:

```bash
GIT_SSH_COMMAND="ssh -i ~/.ssh/universities" git -C /opt/makonbook-universities pull
docker compose run --rm -v /opt/makonbook-universities:/universities:ro api universities import /universities
```

The import checks everything first and stores nothing unless all of it
passes (it lists the problems otherwise). It uploads the logos that changed
to MakonBook's bucket (`R2_UPLOADS_*`, as for editors' images: about 25 MB the
first time, nothing after when unchanged) and prints what it did:
`1698 universities listed (… new, … changed, … unlisted); … with their whole
record, … with a logo`. A university gone from the data stays, unlisted, for
the students who chose it. Students see changes at once (the list's ETag
moves only when something changed).

## Competitions (migration 00046)

Nothing to run: `migrate up` applies 00046 and editors make competitions in
the admin panel (Practice → Competitions). A competition with **reserved**
questions needs questions that are in no mock test: write them as JSON lines
(the same shape as for `practice add`) and load them, then approve each in
the admin panel before publishing:

```
docker compose run --rm -v /tmp/cup.jsonl:/cup.jsonl api practice add /cup.jsonl
```

## The Arena (migrations 00055, 00056, 00057)

Live duels and cups (spec 32). Nothing to configure: `migrate up`, then
`up -d`. Two things to know:

- The duels are played by the `api` container itself (`makonbook serve`),
  which keeps the queue and the matches in memory: run **one** `api`
  container, as the compose file does. A restart is fine: matches being
  played are read back from the database and go on (the open question is
  asked again); cups are kept in the database and pick up where they were.
- The browser keeps a stream open (`/v1/arena/stream`, server-sent events).
  The API tells nginx not to buffer it (`X-Accel-Buffering: no`) and sends a
  line every 15 seconds, so the edge's `proxy_read_timeout 60s` never closes
  it. No nginx change is needed.

## Automatic moderation (migration 00059; spec 33)

What students write for others (Arena chat, cup names, usernames and typed
names, shared decks, Arena reports) is checked by Claude. Off until the key
is set; nothing breaks without it.

1. Make an API key in the Claude Console (console.anthropic.com → API keys),
   in a workspace for MakonBook, with a monthly spend limit you're happy with.
2. On the server, in `.env` (never in the repo):

   ```
   ANTHROPIC_API_KEY=sk-ant-...
   MODERATION_MODEL=                   # optional; empty is claude-haiku-5-5
   MODERATION_DAILY_LIMIT=20000        # optional; checks a day, 0 = no cap
   ```

3. `docker compose run --rm api migrate up`, then `docker compose up -d`.
   The log says `moderation on` with the model, then, once a test check has
   gone through, `moderation: ready`. If it says `moderation: the check
   doesn't work` instead, the key or the model is wrong (the error says
   which); texts go through unchecked until it is fixed.

Cost: one check is a short request (about 1,500 tokens in, a few hundred
out). With the default, Claude Haiku 5.5, that is about three hundredths of a
cent a message (some $3 for 10,000 messages), and quick enough that chat
feels instant. `MODERATION_MODEL=claude-opus-5-6` judges the hard cases
better, at about a cent a message and a few seconds before others see it.
It can be changed any time with a restart.
The daily cap stops a flood from running up the bill: past it, texts go
through unchecked until midnight (school time).

If the check can't answer (no network, a bad key, an outage), texts go
through unchecked and the log says `moderation: check failed`: chat never
stops. Anything suggesting self-harm goes to the Telegram alert chat
(`TELEGRAM_BOT_TOKEN`, `TELEGRAM_ALERT_CHAT_ID`) with a link to the admin
panel's Arena page, where the office also sees the reports, what the check
took down, and who is muted, and can undo any of it.

The API container needs to reach `api.anthropic.com` over HTTPS (it already
reaches the internet for Eskiz and Telegram; nothing to open).

## Mako the tutor (migrations 00060 to 00062; spec 34)

On with the same `ANTHROPIC_API_KEY` as moderation (`TUTOR=off` turns him
off). Defaults, all optional in `.env`:

```
TUTOR_MODEL_EASY=claude-haiku-5-5     # easy and medium questions
TUTOR_MODEL_HARD=claude-sonnet-5-6    # hard ones
TUTOR_DAILY_LIMIT=50                  # typed messages a student a day
TUTOR_SCHOOL_LIMIT=6000               # everyone's together a day (the typed messages' ceiling)
TUTOR_REMIX_LIMIT=1                   # new remixes a student may have made...
TUTOR_REMIX_DAYS=15                   # ...in any this many days (the pool's are free)
```

None of these limits apply to the demo student (`demo.student`), whose
messages don't count toward the school's 6,000 either.

After `migrate up`, make the guides for the whole bank ahead of time, at
half price (it waits for Claude's batch, usually under an hour):

```bash
docker compose run --rm api tutor prepare 5000
```

Without it, each guide is made the first time a student needs it (a few
seconds' wait for that first hint), and the questions of every set are
warmed as the set starts. Questions with a figure always get theirs then.

What it costs (estimates; Claude's thinking is billed as output and is the
uncertain part). Hints, Explain, Why not, Solve together's start and "I'm
not sure", checking a remix and remixes already in the pool are free once a
question's guide exists.

| | Haiku (easy, medium) | Sonnet (hard) |
|---|---|---|
| A guide, once per question | about 0.2 cents (0.1 through `tutor prepare`) | about 3 cents (1.7) |
| A typed message | about 0.05 cents | about 0.7 cents |
| A new remix (written, then solved blind) | about 0.3 cents | about 5 cents |

The bank's guides through `tutor prepare`: about $6 for every 1,000
questions, once. A month of typical use by 600 students (half of them on a
school day, six typed messages each, a new remix every 15 days): about $130.
The most it can come to: the school's 6,000 typed messages a day, about $16
a day at the usual mix of questions ($42 if all were hard), and new remixes
about $2 a day. The log names the models and the limits at start (`tutor
on`); `tutor_messages` keeps each answer's tokens.

## The question bank's answers (migration 00045, once)

After `migrate up` has applied 00045, fill the question bank's answers from
the level checks, homework and practice sets finished before it, so students'
solved counts and analytics include them (safe to run again):

```bash
docker compose run --rm api practice backfill-answers
```

## The Library's books

SAT MAKON's books (spec 25) live in the private repository
`nazacd/makonbook-library`: `books/` (a `.json` and a `.pdf` per book) and
`covers/`. The server reads a read-only checkout. Once, a deploy key of its
own:

```bash
ssh-keygen -t ed25519 -f ~/.ssh/library -N "" -C "makonbook server"
cat ~/.ssh/library.pub
```

On GitHub: **makonbook-library → Settings → Deploy keys → Add deploy key**,
paste it, "Allow write access" **off**. Then:

```bash
GIT_SSH_COMMAND="ssh -i ~/.ssh/library" \
  git clone git@github.com:nazacd/makonbook-library.git /opt/makonbook-library
```

After `migrate up` has applied 00041, and each time a book is added or changed:

```bash
GIT_SSH_COMMAND="ssh -i ~/.ssh/library" git -C /opt/makonbook-library pull
docker compose run --rm -v /opt/makonbook-library:/library:ro api library import /library
```

The import checks everything first and stores nothing unless all of it
passes. It uploads new or changed PDFs and covers to MakonBook's bucket
(`R2_UPLOADS_*`) and prints `9 books on the shelf (… new, … changed, … taken
off); … files uploaded`. A book removed from the repository leaves the shelf;
its readers' places are kept in case it returns.

## Question pictures (renderer)

Question pictures (the editors' **Export image**, and later the teachers'
Telegram group) are drawn by a headless Chrome, the `renderer` service in
`docker-compose.yml` (`chromedp/headless-shell`, pinned; about 535 MB of disk,
up to 700 MB of memory while drawing, about 90 MB idle). It is on an internal
network only the API reaches, with no internet: the API hands it each page
whole. Compose sets `RENDERER_URL` for the API, so after copying the new
`docker-compose.yml`:

```bash
docker compose pull renderer && docker compose up -d
```

To check it, draw one question into `/tmp` on the server:

```bash
docker compose run --rm -v /tmp:/out api practice picture DAY3 english-m2-04 original /out/q.png
```

`original` is the bank's own question (its text from the questionbank's
`original.jsonl`, its screenshots); `fix` the AI's fixed version with the
changes highlighted; `question` the question as it is now.

## Exam tests: the examiners' library (migration 00075; spec 40.5)

Exam sittings are sat on tests from the examiners' library (admin panel →
Exams → Tests). Only the exams right reads it: examiners, the CEO and IT
moderators. A test is either an **imported PDF** (Claude reads every question,
redraws the figures, solves each question twice, flags what needs a look, and
an examiner reviews and approves it) or an **old exam variant**. Each test
has its PDFs in MakonBook's private bucket (`R2_UPLOADS_*`): the original, the
booklet laid out by SAT MAKON's template with its answer sheet at the end, and
the key.

**What 00075 does.** Every old exam variant becomes one library test for each
subject it has questions of: `<code>-M` (Math) and `<code>-RW` (Reading and
Writing). It is Ready when every question was approved, else To review.
Every sitting then points at its test, and a test is in one sitting only. In
the first minutes after the deploy the worker makes each test's booklet and
key. Migrating down deletes the library, and with it every sitting made after
00075, with their seats, marks and re-checks. An image from before 00075
can't make sittings on the new schema, so to roll back past it, run
`migrate down` with the newer image first.

**The typesetter** (`cmd/typesetter`, the `typesetter` service in
`docker-compose.yml`, image `nazacd/makonbook-typesetter`) is LaTeX and the PDF
tools in a container that only the API and the worker reach, on an internal
network with no internet. Its image is large (TeX Live, over a gigabyte), and
it is allowed 1 GB of memory while it lays out a booklet. Compose sets `TYPESETTER_URL` for both
and gives the worker 1 GB, since an import holds a PDF and its page images.
Copy the new `docker-compose.yml` to `/opt/makonbook-api`, then:

```bash
docker compose pull
docker compose run --rm api migrate up
docker compose up -d
```

Uploads are larger than the edge allows the admin host (1 MB), so
`deploy/nginx-admin.conf` has two new locations: `location = /v1/admin/exam-tests`
(41 MB, a test's PDF) and the figures' `location ~ …/figures/` (6 MB). Put both
in the edge's `admin.makonbook.uz` HTTPS block (PART 2 in
`/opt/sat-makon/makonbook/nginx/default.conf`, step 4), just above its
`location / {`, with an editor that saves in place (nano; see "Append, don't
rewrite"), then:

```bash
docker exec makonbook-nginx grep -c "exam-tests" /etc/nginx/conf.d/default.conf   # expect 2
docker exec makonbook-nginx nginx -t && docker exec makonbook-nginx nginx -s reload
```

Without them, an import fails with "413 Request Entity Too Large" from nginx.

Importing is on when the API has `ANTHROPIC_API_KEY`, the uploads bucket and
the typesetter; without any of them the Tests page says "Importing is off on
this server", and examiners can still edit and approve the tests already
there. `EXAM_IMPORT_MODEL` in `.env` changes the model; leave it empty for the
default in the code (`examtests.DefaultModel`).

What an import costs (an estimate; the solving is the larger part, two
solutions a question with thinking): about 30 cents a question, so about $30
for a whole SAT of 98 questions and under $10 for a module of 27. Each job
keeps its tokens:

```bash
docker exec db psql -U postgres -d makonbook_api -c "
SELECT t.code, j.kind, j.tokens_in, j.tokens_out, j.finished_at
FROM exam_test_jobs j JOIN exam_tests t ON t.id = j.test_id
ORDER BY j.created_at DESC LIMIT 20;"
```

## The teachers' group review bot

The `bot` service (`makonbook review-bot`) posts each yellow or red question
that has an AI fix to the teachers' Telegram group: the bank's original and the
AI's fix as pictures, then Approve / Deny. One vote per Telegram account,
hidden totals until the decision: red needs 10 approvals or 5 denials, yellow
5 and 5. Approved: the fix is applied (a version "Teachers' group") and the
question approved. Denied: it stays for the editors, with the reasons the bot
asks each teacher who denied in a private chat. It posts one question an hour
from 08:00 to 23:00 (Tashkent) while fewer than 20 are undecided; nothing at
night. A question that doesn't get enough votes in 48 hours closes ("not
enough votes", buttons removed) and stays for the editors, so the next one
takes its place. To change the numbers: `docker exec -i db psql -U postgres -d
makonbook_api -c "UPDATE review_bot SET max_open = 20, vote_hours = 48"`. Questions an editor has already changed, or that need a person (a photo
to replace), are left to the editors.

The same bot posts students' question reports ("Report an issue", spec 9.6):
the question's picture and what the students wrote, under Genuine issue / Not
an issue, at any hour (within 30 seconds of the report). Three genuine votes send it to Claude (`REPORT_FIX_MODEL`, empty is
claude-opus-5-6, with the same `ANTHROPIC_API_KEY` as moderation), which fixes
it; the fix is applied at once as a new version and the bot replies with a
picture of the change. Three "not an issue" close the reports. What the AI
can't fix stays open in the panel's Issue reports for the editors. The log
says `report fixes on` with the model. A fix is one Opus request with the
question and its picture, a few cents each. The numbers:
`UPDATE review_bot SET report_approvals = 3, report_denials = 3, report_max_open = 10`.

Once:

1. In Telegram, **@BotFather → /newbot**; keep the token. Then **/mybots → the
   bot → Bot Settings → Allow Groups → on**.
2. Add the bot to the teachers' group and make it an **admin** (it only needs
   to post messages).
3. On the server, in `.env`: `TELEGRAM_REVIEW_TOKEN=<the token>`, leave
   `TELEGRAM_REVIEW_CHAT_ID` empty, and `docker compose up -d`.
4. `docker compose logs bot`: the line `added to or removed from a chat` shows
   the group's ID (a negative number like `-1001234567890`; Telegram keeps the
   news of the bot being added for a day). If it isn't there, write
   `/start@<the bot's username>` in the group and look again (a line `a
   group's ID`). Put it in `.env` as `TELEGRAM_REVIEW_CHAT_ID` and
   `docker compose up -d` again.

The bot starts posting at the next full hour between 08:00 and 23:00. To stop
it for a while: `docker compose stop bot`.

When an update changes how question pictures look, the bot replaces the photos
of the questions still open in the group when it restarts (a few seconds per
picture; the log says `redrew open posts`). Decided ones keep their pictures.

## SAT results (migration 00067; spec 37)

Teachers post their students' SAT score reports in the results group
("Results Of SAT Makon"). The results bot takes every PDF sent there, checks
it is College Board's own file, finds the student in HolliHop and credits each
subject to the teacher who taught it before the test; the admin panel's
SAT results → Statistics shows the counts (Math 770 and Reading and Writing
700 by default, set in SAT results → Settings by a manager, the CEO or the IT moderator). The bot answers every PDF in
the group: who it counted it for (each subject and its teacher), or why it didn't; a counted one also
gets a 🏆 reaction.

Once:

1. In Telegram, **@BotFather → /newbot**; keep the token. **/mybots → the bot
   → Bot Settings → Allow Groups → on** and **Group Privacy → off** (it has to
   read the teachers' messages, not only commands). The token is this bot's
   alone: not the review bot's (`TELEGRAM_REVIEW_TOKEN`) or any other
   program's, since only one program can read a bot's messages.
2. Add the bot to the results group and make it an **admin** (to read every
   message, reply and react). Turning Group Privacy off only takes effect for a
   group the bot joins afterwards: if it was already in the group, remove it
   and add it again, or simply make it an admin.
3. On the server, in `.env`: `TELEGRAM_RESULTS_TOKEN=<the token>`,
   `TELEGRAM_RESULTS_CHAT_ID=-1002603006385` (the group's ID; if it changes,
   leave it empty and `docker compose logs results-bot` shows the ID when the
   bot is added, or after `/start@<the bot>` in the group) and
   `TELEGRAM_RESULTS_SKIP_TOPICS=987` (the DTM topic: the number in the link
   of any message in it, `t.me/c/2603006385/987/…`). Then
   `docker compose up -d`.
4. Check that it runs: `docker compose ps` lists `results-bot` (the compose
   file on the server has to have the service; copy it from
   `deploy/docker-compose.yml` if not), and SAT results → Results
   settings shows the bot as **Working**. In the group, `/status@<the bot>`
   answers whether it reads the group.

The bot needs the HolliHop settings the API already has. From then on, only
College Board's own PDF counts; pictures get a reply asking for the PDF.

When a PDF gets no answer, Results settings says what is wrong (the bot
checks itself when it starts and every ten minutes):

- **Not started**: the bot never ran with this database. `docker compose ps`
  and `docker compose logs results-bot`: the service is missing from the
  compose file, or `TELEGRAM_RESULTS_TOKEN` is empty (the bot waits idle
  then).
- **Not running**: it ran, but not in the last three minutes. `docker compose
  logs results-bot`, then `docker compose up -d`.
- **Needs a fix**, with what to change: the token is wrong; a webhook is set,
  or another program reads this bot's updates (the same token used twice); the
  bot isn't in the group (or `TELEGRAM_RESULTS_CHAT_ID` is another group's); it
  can't see the teachers' messages or can't answer (make it an admin).

A file the bot couldn't take (Telegram or the database failing) is tried
again for about five minutes; then the sender is asked to send it again.

Each PDF is read in a short-lived process of its own (`makonbook
read-report`, at most 20 seconds and about 100 MB, inside the container's
192 MB). "a PDF was given up" in the bot's log is a damaged file that ran into
those limits: it was answered as not a report, and nothing needs doing.

### Online students

A student HolliHop doesn't have in a group before the test (the online ones,
often: not there at all, nobody alike enough, or only joined a group later)
counts for the teacher of the Telegram account that sent the report: in
Results settings → each account's teacher, choose the teacher. HolliHop still
comes first: a student it had in a group before the test, or a name that fits
several, is never online. After choosing, the account's results are settled
again at once; Match again does the same for everyone. A result someone
marked Not ours goes online too when HolliHop had no sure student for its
name; anything else a person decided (in Certificates) stays as they left it:
change those by hand.

### The group's history

The group's export (PDFs and pictures, with what a person read off each
picture) is loaded once with `makonbook results import <folder>`. The folder
(`manifest.json` and `files/`) holds students' names and scores: it is never
committed, and is deleted from the server after the import.

```bash
scp -r import/ deploy@<vps>:/tmp/sat-import
docker compose run --rm -v /tmp/sat-import:/import:ro api results import /import
rm -r /tmp/sat-import
```

It takes a couple of minutes (each file is matched against HolliHop) and ends
with the counts: results counted, to review, not ours and rejected. Running it
again changes nothing. Then open SAT results → Certificates → To check in the
admin panel: the results there wait for a person to choose the student (or the
teacher).

When students are added to HolliHop later, SAT results → Results settings →
Match again (or `docker compose run --rm api results rematch`) matches every
result again by the rules as they are now; a student or a teacher a person
chose stays.

### Bonuses, the last teacher and Claude's check of names (migration 00080)

SAT results → Bonuses shows each teacher's bonuses for one SAT date (spec
37.11), from the bonus table in Results settings. A subject goes to the
teacher who taught the student last for more than a month, and earns no
points and no bonus when the student left the subject's group more than 2
months before the test (spec 37.4). Names less than 95 % alike are checked by
Claude with the key moderation already uses (`ANTHROPIC_API_KEY`; optional
`SAT_NAME_MODEL`, empty is claude-haiku-5-5): its yes counts the result, its
no sends it to Certificates → To check with its reason. Without the key the
old rule stands. Each name is asked about once, a few hundredths of a cent.

After deploying it, once: `docker compose run --rm api migrate up`, then
`docker compose up -d`, then press **Match again** in Results settings (or
`docker compose run --rm api results rematch`), so the past results follow
the new rules. Some subjects move to another teacher, some stop earning
points, and a few names go back to To check; Certificates shows why on each.
Check the bonus table in Results settings while there.

### Two months, no Online bonuses, the latest score (migration 00081)

The cut-off is two months; the Online department has no bonuses; a student's
latest score has the points of each subject and cancels the points of their
scores before it (spec 37.7, D69), which keep their bonus; each certificate
shows the student's score history. These are worked out whenever a page is
read: nothing to run for them. Claude is now told that the office mistypes
names, and its answers to the old instructions are asked again (migration
00081 keeps each answer's edition).

After deploying it, once: `docker compose run --rm api migrate up`, then
`docker compose up -d`, then press **Match again** in Results settings, so
the names still waiting or counted without a person are asked about again.

### The teachers' portraits

The statistics show each teacher's portrait (spec 37.10). One at a time:
Results settings → Teacher portraits → Upload. All at once, from a folder of
pictures each named by the teacher's HolliHop id (`117.jpg` or
`117-yusupov-kamron.jpg`; JPEG, PNG or WebP, at most 512 KB):

```bash
scp -r portraits/ deploy@<vps>:/tmp/portraits
docker compose run --rm -v /tmp/portraits:/portraits:ro api results portraits /portraits
rm -r /tmp/portraits
```

It prints each teacher it set, skips files not named by an id (the
placeholder), and ends with the teachers who have results but no portrait.
Running it again replaces them. A teacher who left long ago (whom MakonBook
never stored) takes a portrait as long as they have results; a teacher merged
into another (Results settings → Teachers counted as one) gives it to that
one. The portraits are never committed.

## Demo accounts for app store review

Google Play (and the App Store) ask for accounts the reviewer can sign in
with. MakonBook has three, all with the password `DEMO_PASSWORD`:

- **`demo.student`**, a fictional "Demo Student" in two fictional classes (SAT
  Math and SAT English, branch "SAT MAKON (demo)"), with their schedule, eight
  weeks of attendance, practice results over the last six weeks that go up and
  down but rise (Day 1 1240, Day 2 1290 and 1340, Days 3–7 1310–1390, Day 8
  1380, Day 9 1410 and 1520) and a parent code.
- **`demo.teacher`**, the fictional teacher "Nodira Aliyeva": the SAT Math
  class and "SAT Practice (demo, open all day)", a class every day from 00:00
  to 23:59 so the reviewer can open attendance (QR, marks) whenever they look.
  The classes have ten fictional classmates with practice results.
- **`demo.support`**, the fictional support teacher "Kamola Rashidova": helps
  both classes' teachers, has an individual lesson of their own (Monday to
  Saturday, 11:00), evening hours with one lesson held and two planned, two
  students waiting, and the homework checks. The open class's check can be
  marked at any hour of the day.

None of it is in HolliHop, and it stays apart from the school's data: the sync
never touches it, admins' lessons, support teachers, homework checks, reports
and code search leave it out, attendance taken in it is never written to HolliHop, and a parent's report
about the demo child doesn't go to Telegram. In the Arena a demo account plays
bots and the other demo accounts only: it reads everything, and nothing it
writes reaches a real student.

Once:

1. Choose a password (8+ characters) and put it in `.env`:
   `DEMO_PASSWORD=<the password>`, then `docker compose up -d`.
2. `docker compose run --rm api demo`: it makes the accounts and prints the
   parent code and the practice results.
3. In Play Console → **App content → App access**: "All or some functionality
   is restricted", then add the logins (`demo.student`, `demo.teacher` and
   `demo.support`, the password) and a note such as: *Sign in on the "Sign in" screen. The student
   account shows classes, attendance and practice results; the teacher account
   can take attendance in "SAT Practice (demo, open all day)" at any time;
   the support teacher account can check its homework.
   Parent mode: on the first screen tap "Ota-onalar uchun" and enter the parent
   code shown in the student's Profile.*

The worker brings them up to date every day: the attendance and the practice
dates move along with the calendar, the teacher's attendance from earlier days
is cleared, and a password or username a reviewer changed goes back. A result
needs its test published; until it is, the command says so and skips it. To
delete the accounts: remove `DEMO_PASSWORD` from `.env`, `docker compose up -d`,
then `docker compose run --rm api demo remove`.

## Parents

Parents have no accounts. Every student has a permanent **5-digit parent code**
(the worker gives codes to new students every hour; a student sees theirs in the
app's Profile). In the app, **Ota-onalar uchun** on the first
screen takes the code and shows that child read only, in Uzbek or Russian:
lessons, attendance, homework, grades, and the teachers with their phone numbers. A parent can add several children.

**The new pages (migration 00105; spec 12.6, 12.7).** Nothing new in `.env`: `docker compose pull && docker compose run --rm api migrate up &&
docker compose up -d`. 00105 adds six columns to `teachers`; it waits at most 5 seconds for a lock and then gives up with "canceling statement due to
lock timeout" (nothing of it is applied: run it again a minute later). The old API and worker work on beside the new schema. Then, before the phone app is out:
1. Panel → HolliHop → Issues → *Teachers parents can't call*: it says why (no number, or who else has it). Give each a number of their own, in HolliHop or on the Employees page.
   Where the number is the teacher's all the same, press *It is the teacher's*. Look through the numbers a student of the same surname has too: one can be the other parent's. Below it, *Groups without attendance in the app*: their parents can't be told that a child came.
2. Panel → Parents → *The school's phone*.
3. Tell the teachers that parents see their phone number, and that they can add a Telegram username in their profile. Employees → *Telegram usernames for parents* shows them all.

To go back: the image before works with the new schema. `migrate down` drops the usernames teachers set, what the office said of numbers, the school's phone and the known networks.

**Reports.** "Report a problem" in the app goes to the admin panel
(**Parents**, for the admins of the student's branches: answer, then *Mark
handled*; the parent sees the answer in the app) and to the Telegram chat of
`TELEGRAM_BOT_TOKEN` / `TELEGRAM_ALERT_CHAT_ID` (the sync alerts chat), with a
link to the panel. Without those two settings reports are only in the panel.

**A parent asks the office for the code.** Admin panel → Parents → *Find a
parent code* (by the student's name). Give it only to the student's own parent:
it shows where the child is and when.

**Guessing.** Five digits can be guessed, so wrong codes are limited (right ones aren't): 5 in 5 minutes on a phone, 10 in 10
minutes and 40 a day from a network. There is no limit for everybody together, so nobody can keep other parents out; somebody
with very many networks is stopped by the office (what guessing takes: spec 12.2). An alert comes to the Telegram chat
within the first dozens of tries when they come from several networks (or at 20 in an hour from one, 50 from anywhere). Who mistypes and gets in isn't counted, so a release day alone sets nothing off.
**When it comes** and no crowd of parents is signing in just now: press Panel → Parents →
*Only phones and networks used before*, for some hours: parents who are signed in don't notice, new phones can sign in at the school and wherever teachers or parents used the app
before, also right after a release. It goes off by itself. `docker compose
logs api | grep parent/login` shows the requests. Restarting the API begins the counts anew. A code can't be changed yet; ask for that if a code leaks.

## Homework checks and parent alerts (migrations 00085 to 00092; spec 43)

**What it does.** The admin panel (Support → a support teacher → *Teachers
they serve*) attaches teachers to a support teacher. On each lesson day of
those teachers' groups the worker lays out a **homework check** for the
support teacher, who marks every student done or not done in the phone app
from the lesson's start and finishes it; the parents of the students marked
not done are told by **SMS** (PlayMobile), by the **parents' Telegram bot**
and in the **app**. After **every** lesson with attendance taken, in any group, the
parents of the students absent are told the same ways, 10 minutes after the
latest of the lesson's end, its attendance being finished and the last change of its
marks (never more than 24 hours after the lesson's end). When the
attendance doesn't look taken (nobody present, or closed by itself with more than half
absent), only the parents of students the teacher marked absent by hand are told; the
alerts' log says so. Homework is told once the attendance says the
student is there, or 30 minutes after the lesson's end without one. The panel shows the day's checks, the alerts' log and the
clashes (Support → Homework checks, Parent alerts, Clashes). Parents'
numbers come from HolliHop's contact persons with the sync; students without
one are listed in HolliHop → Issues.

**Deploy.**

0. In the server's compose file give the `worker` service
   `stop_grace_period: 75s` (as in `deploy/docker-compose.yml`): a message being
   sent when the worker stops is then finished and recorded, not lost track of.
1. `docker compose pull && docker compose run --rm api migrate up && docker
   compose up -d` (00085 to 00092): **`up -d` only after `migrate up`
   succeeded** (the `&&`), because the new API and worker don't start with
   migrations missing, while the old ones keep working. Not during a sync (every
   15 minutes; the nightly full one takes longer) nor a backup. Each migration
   waits at most 5 seconds for a lock and then gives up with "canceling statement
   due to lock timeout" instead of making the apps wait: nothing of that one is
   applied, those before it are (`migrate up` doesn't say so then); run the same
   command again a minute later until it succeeds. While 00086 waits, the
   notifications' lists wait with it, at most those 5 seconds; while 00090 waits, everything that
   reads `enrollments` (lessons, groups, sign-in) does. The old API and worker work on beside the new
   schema, and the old worker can send what the new API writes: a homework alert is
   as before, one that waits for the attendance is in a table it doesn't read, and
   absences are written by the new worker only, which starts when the old one has
   stopped (one `worker` container: don't scale it). The next sync (within 15 minutes)
   copies the parents' numbers; the nightly full sync reads every student's.
   Then **nginx**: `deploy/nginx-api.conf` has a new location for Mako's
   explanation of a homework mistake (`…/mako`), which may take 58 seconds: it
   waits 75 instead of 60. Copy that `location` block into the api.makonbook.uz
   `listen 443` server of `/opt/sat-makon/makonbook/nginx/default.conf` (step 4:
   write the file in place), just above its `location / {`, and reload:

   ```bash
   docker exec makonbook-nginx grep -c "homework/mistakes" /etc/nginx/conf.d/default.conf   # expect 1 or more
   docker exec makonbook-nginx nginx -t && docker exec makonbook-nginx nginx -s reload
   ```

   Without it a slow explanation ends as "504 Gateway Time-out" in the phone app;
   asking again shows the one he made meanwhile.
2. **First the teachers' phone app.** Leave `TELEGRAM_PARENTS_TOKEN` empty and
   `PARENT_SMS_ABSENCE=off` until the teachers have the version of the phone app
   that shows, before Finish, how many parents would be told of an absence
   (`parents_to_tell`). Without it a teacher who presses Finish with one student of
   fifteen scanned tells 14 parents and doesn't know it. The token turns on
   absences and homework by the bot together. `PARENT_SMS` (homework only)
   needn't wait.
   Then the parents' bot: create a bot with @BotFather (name it for parents, for
   example "SAT MAKON Ota-onalar"), put its token in `.env` as
   `TELEGRAM_PARENTS_TOKEN=…`, and add the `parents-bot` service of
   `deploy/docker-compose.yml` to the server's compose file. `docker compose up
   -d`; `docker compose logs parents-bot` says "parents bot started" with its
   username. Give parents the link `https://t.me/<username>`. The worker and
   the API need the same token (they send the alerts and know there is a bot).
3. The SMS: ask PlayMobile to approve the two texts (in
   `internal/homework/texts.go`, `HomeworkSMSUz` and `AbsenceSMSUz`), or a
   template of each with the variables `name`, `subject` ("matematika", "ingliz
   tili", or the group's name when neither it nor the course the group follows says one) and `date` (then `PLAYMOBILE_PARENT_TEMPLATE_ID=`
   and `PLAYMOBILE_ABSENCE_TEMPLATE_ID=` their ids). Until then leave `PARENT_SMS=off`: alerts go by the bot and the app
   only. Then `PARENT_SMS=on` (and `PARENT_SMS_LANG=uz`, `ru` or `both`) and
   `docker compose up -d`. It uses the same `SMS_PROVIDER=playmobile` account
   as the sign-in codes; with another gateway the services don't start.
   Absences by SMS have a **switch of their own**, `PARENT_SMS_ABSENCE=on` (off by
   default: one SMS per absent student and parent's number after every lesson,
   so look at a week's absences first). Only lessons that end after the worker
   started with it on are told by SMS; the same for the bot and its token. By the
   bot and in the app absences are told without a switch.
4. HolliHop's "the system may use this mobile" isn't heeded: messages go to all
   the parents' numbers. The panel's HolliHop → Issues, and `makonbook sync`'s
   summary (`allow_system_messages`), say how many allow it, don't, or don't
   say, to decide whether it should be.
5. Attach the first support teachers' teachers in the panel. Checks appear for
   lessons from then on (the worker plans the day's every two minutes).

**Roll back.** The worker before these migrations stops at an absence alert (it
looks for its homework check), and sends nothing more. So undo the migrations
**before** the image goes back, with the new image still set in `.env`:

```bash
docker compose stop worker parents-bot api
for i in 1 2 3 4 5; do docker compose run --rm api migrate down; done   # 00092, 00091, 00090, 00089, 00088
```

Then set the previous `sha-…` in `.env` and `docker compose up -d`. This is for going
back to an image with 00087; look at `migrate status` first, and run only the downs
of the migrations the older image doesn't have. It deletes the absences' log and
what waited (homework not told yet stays untold); homework alerts, checks and links stay.

**When something is wrong.** Support → Parent alerts shows each alert's status
and error. SMS and bot messages go from 08:00 to 22:00 (a check finished later:
at 08:00), and not later than 24 hours after the check or the lesson's end. A refused one is tried
again after 1, 5, 15 and 30 minutes and then every hour until then; one with no clear answer (a
timeout) is "Unclear, not sent again", because it may have arrived; a chat that
blocked the bot is unlinked. The admins' chat is told of the alerts that failed or
stayed unclear, once an hour at most, with counts and reasons. The sync tells it
when HolliHop sends no contact persons at all, or when the runs of a day would
drop more than 20 percent of the parents' numbers, and again every week while
that holds: no number is dropped (new and changed ones still go in) until it is
well again, or until `makonbook sync full --allow-mass-change` says the change is
real (that flag lifts the sync's other mass-change guard too: look at what the
run would do first). `docker compose logs worker |
grep homework` shows the sending; numbers are never written to the log.

## What the app stores ask for (migrations 00097 and 00098; spec 45)

**What it does.** The phone app asks once whether the AI may read what a person writes, lets them report an answer of
Mako, shows the Arena chat's rules, and links the privacy policy. Nothing changes for the web and for older apps, which
don't ask.

**Deploy.** `docker compose pull && docker compose run --rm api migrate up && docker compose up -d`. 00097 only makes new
tables; 00098 adds two empty columns to `apple_links` and triggers to `students`, `support_log`, `data_quality_issues` and
`auth_sessions`, which stops writing to them for a moment (not during a sync nor a backup). It waits 5 seconds at most and then
gives up with "canceling statement due to lock timeout": nothing of it is applied, run it again a minute later.
The old API and worker work on beside the new schema. In `.env`, all optional:

- `CONTACT_EMAIL`: the address people see in the app's rules and privacy pages. Use the school's, and the same one as in
  the stores. Empty: no address is shown, which Apple may refuse.
- `PRIVACY_URL`: the privacy policy; without it the page the stores' listings name.
- `APPLE_TEAM_ID`, `APPLE_KEY_ID`, `APPLE_PRIVATE_KEY`: see *Sign in with Apple* below.

**Someone should look, daily.** Admin panel → Arena moderation → *Waiting for a person*: the new names, cup names and shared
decks of those who said no to the AI; other people see them once they are accepted. The number is in the menu, and once a day,
from 10:00, the alerts chat (`TELEGRAM_ALERT_CHAT_ID`) hears how many wait. Only the CEO and the IT moderator have this page. Issue reports → *Mako's answers*: what
students reported.

**Roll back.** The old image doesn't know anybody's no and would send their texts from its first minute, so the AI's key goes
out **in the same step**. Leave the migrations in place. Put the previous commit in the first line and run it as one block. If
something fails, run it again as it is: it changes nothing before it has the old image, and never overwrites the copy of `.env`:

```bash
cd /opt/makonbook-api && OLD=sha-<the previous commit> &&
docker pull "nazacd/makonbook-api:$OLD" &&
{ [ -e .env.before-rollback ] || { date -u +%FT%TZ > .rollback-began && cp -p .env .env.before-rollback; }; } &&
sed -i -e "s|^API_IMAGE=.*|API_IMAGE=nazacd/makonbook-api:$OLD|" -e 's|^ANTHROPIC_API_KEY=.*|ANTHROPIC_API_KEY=|' .env &&
grep -E '^(API_IMAGE|ANTHROPIC_API_KEY)=' .env && cat .rollback-began &&
docker compose up -d
```

It must print the old `sha-…`, a key with nothing after the `=`, and the time it began (no `API_IMAGE` line? add
one to `.env`, or the newest image starts). A `.env.before-rollback` left from an earlier rollback must be gone before you begin:
the way back below removes it. The API's log then says `what students write isn't checked`.

*Meanwhile, for everybody*: chat messages, names, cup names, shared decks and reports are checked by nobody, so someone should
read the Arena's chat and its open reports; Mako is off, and homework goes on without him; SAT names are matched by likeness
only; question reports go to the editors; the examiners can't import a PDF. Nothing waits in the panel: what those who said no
write shows at once, like everybody's. An account deleted now isn't revoked at Apple.

*Nothing to repair*: the no of people whose accounts are merged, joined or enrolled meanwhile, and what waited of a deleted
account. The database takes care of both, whatever image runs (00098).

*Going back to the new image*:

```bash
cd /opt/makonbook-api && BEGAN=$(cat .rollback-began)
# Homework finished without Mako stays finished when he is back.
docker exec db psql -U postgres -d makonbook_api -c \
  "UPDATE foundation_revisions SET asked_at = now() WHERE solution_opened_at IS NOT NULL AND explained_at IS NULL AND asked_at IS NULL;"
[ -e .env.before-rollback ] && cp -p .env.before-rollback .env && docker compose pull && docker compose up -d && rm .env.before-rollback
# What nobody checked: read it once.
docker exec db psql -U postgres -d makonbook_api -c \
  "SELECT id, channel, created_at, body FROM arena_messages WHERE created_at >= '$BEGAN' AND review = 'none' AND player_id IS NOT NULL ORDER BY id;"
docker exec db psql -U postgres -d makonbook_api -c \
  "SELECT code, name FROM arena_cups WHERE created_at >= '$BEGAN'; SELECT title, description FROM vocab_user_decks WHERE published_at >= '$BEGAN';"
```

A message that must go: report it in the app, and take it down under Arena moderation. A text that waited since before the
rollback may be older than what the person has now: refuse it if so.

Undoing the migrations as well (`migrate down` twice, with the new image) forgets everybody's answers, the reports, what still
waits and what is still to revoke at Apple.

```bash
docker exec db psql -U postgres -d makonbook_api -c \
  "SELECT what, allowed, count(*) FROM person_permissions GROUP BY 1, 2;"
```

## Support teachers without a HolliHop card (migrations 00093 to 00095; spec 36.6)

**What it does.** Support → Teachers → *Add a support teacher* → *New support teacher* makes the account of someone
HolliHop doesn't list. They sign in with their phone, the first time with its last 4 digits. When HolliHop gets a card
with the same phone, first name and surname (and a lesson on the schedule in that branch), the next sync makes the two one account; when
the name differs at all, or the card teaches only outside the account's branch and those of who made it, the pair shows on
Support → Teachers under *Same phone*. Someone who leaves is switched off on their page.

**Deploy.** Nothing new in `.env`. `docker compose pull && docker compose run --rm api migrate up && docker compose up
-d`, not during a sync nor a backup: 00093 locks `teachers` for a moment, waits at most 5 seconds for it, and then gives
up with "canceling statement due to lock timeout" (nothing of it is applied: run it again a minute later); 00095 does the
same with the tables of signing in. The old API and
worker work on beside the new schema. Add the first accounts **after** `docker compose ps` shows the new `api` and
`worker`: an old API doesn't show who was added here.

**The demo's accounts.** The images before this one delete *every* teacher with an id below zero in one command only:
`makonbook demo remove`, run by hand. (The daily refresh of the demo by the worker deletes no teacher.) From 00093 on the
database itself keeps the accounts made here: the old command removes the demo and skips them. From this image on the
command is limited to the demo's ids.

**Roll back.** Set the previous `sha-…` in `.env` and `docker compose up -d`; **leave the migrations in place**. The
accounts then go on working: they sign in, check homework and give support lessons, and the old sync leaves them alone.
What the old image doesn't do meanwhile: make, correct, switch off or join accounts, or show their pages. A HolliHop
card with an account's number gets no login phone and no issue until the new image is back; a *student* with an
account's number makes both unable to sign in by phone until the number is corrected in HolliHop. A HolliHop teacher
whose support role was switched off sees an empty planner again.

A support teacher **joined** to a card whose lessons ended is let go by the old sync, like any teacher without lessons: they
can't sign in. Once the new image is back its next sync brings them back by itself (within 15 minutes), or *Switch on* on
their page does it at once; either way with the last 4 digits of the phone as the password. The history stays.

Undoing the migrations as well (`migrate down` three times, with the new image still set) keeps the people but loses the
log, the *Same phone* decisions and who switched someone off (they stay off, and can be switched on after a later `migrate
up`, which marks the accounts as the office's again). It also forgets who was joined, so those without lessons in
HolliHop are then let go like other teachers, and whose word each account is: the sync then joins those left only to a card
of their own branch. Between the two, don't run `demo remove`: without the guard it stops with an error at the first account
(it deletes nothing). Never run `DELETE FROM teachers` by hand.

**Someone leaves.** Support → Teachers → their page → *Switch off*, also when they have a HolliHop card: a support teacher
who came from an account made here keeps their access when their lessons in HolliHop end. Marking them fired there ends it
too, with the next sync. A card *deleted* in HolliHop can't be switched on again: add the person as a new support teacher.

**"Try again in a few seconds"** (503) in the panel or at a sign-in: a sync was giving out phone numbers for longer than 5
seconds. Nothing was saved; the same thing works a moment later (an SMS code too: it is spent only with the number).

**When something is wrong.** `docker compose logs worker | grep "support teacher's account"` says who was joined, and who
couldn't be and why (ids only; numbers are never in the log). A joined pair can't be taken apart by itself: Support → the
teacher's page → *What the office did* says when it was and by whom, and `support_log.detail` keeps what gave way.

```bash
docker exec db psql -U postgres -d makonbook_api -c \
  "SELECT count(*) FILTER (WHERE deactivated_at IS NULL) AS switched_on, count(*) AS made_here FROM teachers WHERE source = 'office';"
```

## Support sessions booked by teachers (migrations 00103 and 00104; spec 36.7)

**What it does.** A teacher books a session for their own students at a free time of the support teacher attached to them
(Support → a support teacher's page → *Teachers they serve*). There is nothing to set up and nothing new in `.env`, but a
teacher can only book when they have a support teacher attached, and that one has **weekly hours**. This says who hasn't:

```bash
docker exec db psql -U postgres -d makonbook_api -c \
  "SELECT t.first_name, t.last_name, (SELECT count(*) FROM support_attachments a WHERE a.support_teacher_id = st.teacher_id) AS serves
   FROM support_teachers st JOIN teachers t ON t.id = st.teacher_id
   WHERE st.active AND NOT EXISTS (SELECT 1 FROM support_hours h WHERE h.teacher_id = st.teacher_id);"
```

**Deploy.** `docker compose pull && docker compose run --rm api migrate up && docker compose up -d`. 00103 makes a new
table; 00104 adds columns to the support tables, which are small. Each waits at most 5 seconds for a lock and then gives up
with "canceling statement due to lock timeout": run it again. The old API and worker work on beside the new schema, and
the old apps and web show booked lessons as ordinary ones.

**Afterwards.** `docker compose logs worker | grep "booked lessons"` says how many bookings were told of a change under
them (hours, a lesson in HolliHop, another support teacher), never whose.

**Roll back.** Set the previous `sha-…` in `.env` and `docker compose up -d`; **leave the migrations in place**. Booked lessons
go on as ordinary ones. The old image doesn't show who booked, tells the teacher nothing, and when a support teacher
cancels a booked lesson its students wait for a new time as if they had asked; the teacher can still choose one when the
new image is back. Undoing the migrations as well (`migrate down` twice, with the new image still set) keeps the
sessions and the students in them, and loses who booked them and the notes.

## Employees (migration 00096; spec 44)

The panel's Employees page (CEO, IT moderator, managers: the `staff` right) is filled once from the office's staff list,
the Excel file, with the studio portraits beside it. Neither is ever committed: the list has everyone's phone.

```bash
scp staff.xlsx deploy@<vps>:/tmp/staff.xlsx
scp -r staff-portraits/ deploy@<vps>:/tmp/staff-portraits
docker compose run --rm -v /tmp/staff.xlsx:/staff.xlsx:ro -v /tmp/staff-portraits:/portraits:ro \
  api staff load /staff.xlsx /portraits --support
rm -r /tmp/staff.xlsx /tmp/staff-portraits
```

- It reads HolliHop's employees with the API's `HOLLIHOP_*` (without them, nobody is joined to a HolliHop employee;
  teachers still are). Cleaners are left out.
- The portraits are named by the list's №: `12.jpg` or `12-any-name.jpg`. They become the photos of those who have none;
  a teacher's portrait made before stays.
- Until the studio portraits are made, the original photos (cropped alike) can be loaded the same way. Then load the
  portraits with `--replace-photos` added: each takes the place of that person's photo, their teacher portrait too. Only
  the people in the folder change; a photo set by hand in the panel for one of them is replaced as well.

  ```bash
  docker compose run --rm -v /tmp/staff.xlsx:/staff.xlsx:ro -v /tmp/staff-portraits:/portraits:ro \
    api staff load /staff.xlsx /portraits --replace-photos
  ```
- `--support` makes the list's ACADEMIC SUPPORT rows (interns too) support teachers of their branches (spec 36.6). Rows
  without a mobile number are skipped: add them on Support → Teachers once they have one. Leave the flag out to load the
  list and photos only.
- It ends with a report: who was joined to HolliHop and how, what to look at (a number that is someone else's, a name
  several people have), the photos set and kept, and the support teachers made and not made, with why. Go through "to
  look at" on the Employees page.
- Running it again updates the same people by their № and keeps what was set in the panel; support teachers already made
  are skipped. People are found by their №: a row whose name doesn't agree with the person under that № on the page is
  left alone and named in the report (a list renumbered), so add newcomers at the end of the list.

## Weekly ratings (migration 00099; spec 29.12)

**What it does.** From a Monday the office chooses, a teacher rates each student of a group once a week (0 to 5, by
Sunday 23:59) instead of lesson by lesson; each student missed in a group that is switched on is one fine. **Nothing
changes until that Monday is set**: the API and the panel can go live before the phone app and the web.

**Deploy.** Nothing new in `.env`. `docker compose pull && docker compose run --rm api migrate up && docker compose up -d`.
00099 makes new tables and changes only the rating's small ones; it waits at most 5 seconds for a lock and then gives up
with "canceling statement due to lock timeout" (nothing of it is applied: run it again a minute later). The old API and
worker work on beside the new schema.

**Switch it on.**

1. The teachers' **web** and the **phone app** with weekly ratings are out, and the teachers have updated. An older app and web
   go on rating single lessons (any of them counts for its week) but **show nothing as due**, so a teacher who hasn't updated
   learns of the duty only from the evening reminders. The iPhone app isn't in the store yet: those teachers need the web.
2. The panel, Rating → Rules → *Weekly ratings*: choose the Monday. It can be moved or taken back until that day.
3. On that Monday look at Rating → Weekly ratings: it must not say that HolliHop's lesson days weren't read. Without a working sync
   no week is counted, and nobody is fined.
4. Rating → Lesson calendars: the groups that must be rated are the ones switched on there, as before.

**Holidays.** Where HolliHop has no lesson days in a week nothing is due. To be sure, or for a branch: Rating → Weekly ratings → the
week → *Mark this week as off*, ahead or until it is counted. Taken back more than a day before the week closes, everything is
due again and its teachers get a notice; later than that nobody is fined for the week, whatever happens to the mark, because they were
told it was off. A mark made only after the week closed (on Monday) leaves the fines as they were when it is taken back. The page says
beforehand which of these it is, and keeps who did it, when and why.

The week before that Monday closes by the old rules. The first weekly fines come a week later, on Monday at 12:00 (a
rating made in time on a phone without a connection may come until then), and with them the summary in the admins' chat.
Rating → Weekly ratings shows a week's state by teacher and group at any time.

**After it has begun** the Monday can't be changed any more in the panel. To stop: switch the groups off (Lesson
calendars); what isn't settled yet is then not fined. A fine that shouldn't be there is waived (Missed ratings).

**Roll back.** Set the previous `sha-…` in `.env` and `docker compose up -d`; **leave the migration in place**. Before the
switch nothing changes. After it, the old image shows no weekly ratings and fines nothing: neither the lessons (the
database keeps them out of the old rules) nor the weeks. A week the new worker didn't see the end of isn't fined later either.
`migrate down` deletes the weekly ratings and their fines: only before the switch.

**When something is wrong.** `docker compose logs worker | grep rating:` shows what became due, the fines and the
reminders. "a week isn't counted" has the reason: `days_unknown` (the sync didn't read HolliHop's lesson days after the week was
over, and the week waited for it until Tuesday 12:00: look at the sync's log on Monday; a run blocked by the mass-change guard counts as not read), `worker_down` (it was down on Sunday evening) or `week_off` (the office's mark). Nobody is fined for
that week, and the summary in the admins' chat and the panel say so. Fewer *extra days to rate* count from the next week on.

## Teachers' own homework (migrations 00100, 00101, 00106 and 00107; spec 46)

Teachers upload a PDF, its questions are read into a saved set, and they give it to their groups. And teachers are reminded
when a group has no homework after a lesson.

1. **The worker's memory**, in the server's own `/opt/makonbook-api/docker-compose.yml`. Under `worker:` (not `api:`, `bot:` or another service)
   change this one line (the only one in the file with `768m`):

   ```
       mem_limit: 768m
   ```

   to

   ```
       mem_limit: 1g
   ```

   Nothing else in the file changes. Look at it: `docker compose config worker | grep mem_limit` must say `mem_limit: "1073741824"`. (Where the
   typesetter doesn't answer, the worker reads the PDFs itself, and needs the room.)
2. Then the usual pull, `migrate up`, `up -d`. No change to nginx: uploads come in parts of 512 KB. Everything new is **off**: it can go live before the apps.
3. Reading needs what the exam library's import needs: `ANTHROPIC_API_KEY` and the uploads bucket (the typesetter isn't needed).
   `HOMEWORK_AI_MODEL` in `.env` changes the model that reads and solves homework, and nothing else; leave it empty for the default. The
   exams' `EXAM_IMPORT_MODEL` doesn't touch homework.
4. Once the phone app and the web with the homework screens are out, in the panel, **Homework → Imports** (the CEO and the IT moderator): switch
   *Teachers can import* on. The limits are there too: the size, the pages, the imports a teacher a day, and the money a month (50 dollars at first), with what is used
   and left.
5. **Homework → Groups without homework**: switch the reminder on, also once they are out. Older apps show the message, and its link opens their homework page.

**When a PDF isn't read.** Most troubles pass by themselves: the reading waits and goes on. What only the office can solve comes once to the alerts chat (`TELEGRAM_ALERT_CHAT_ID`) and stands at the top of **Homework → Imports**
with what to do: the AI provider's key, its account's money, a model, the storage, or the month's money. After it is solved nothing has to be pressed; the PDFs that wait are read within half an hour. *Latest imports* on the same page lists each request
that failed with its status and request id, as does `docker compose logs worker | grep "a request failed"`. That line is what to send when something has to be repaired. Sets that stopped before this version go on with *Try again* in the app.

**What it costs** (an estimate by the prices of 25 December 2026; spec 46.3 has the sums, step by step): about **46 cents** for 4 pages with 20 questions, **34 cents** when
the PDF has its own answers, 70 cents if the model thinks twice as long as assumed. 50 dollars are about 100 such sheets. A PDF that turns out to be no homework costs less than
a cent, a book of 40 pages about 10 cents. The page shows what it really was; the worker's log has it for each PDF, step by step
(`docker compose logs worker | grep "what a reading cost"`). With `HOMEWORK_AI_MODEL=claude-haiku-5-5` a sheet costs about 3 cents, but more is misread and more is left for the teacher to check;
`claude-opus-5-6` costs about 90 cents. When the provider changes its prices, `internal/examtests/prices.go` has to follow.

To stop: switch the import and the reminder off in the panel. An image from before 00100 works on the new schema, but doesn't know the sets'
questions: a homework given from a set can't be started there, and one begun shows no questions, until the new image is back. `migrate down` (with the newer image) removes the sets, the
assignments made from them and the students' work in those.

## Push notifications (migration 00073; spec 39)

What the app's notification list holds (new homework, exam times and results,
ratings, support lessons, and more as features add them) also goes to people's
phones. The **worker** sends, through Expo's push service; the API only takes
the phones' registrations.

1. Migration 00073 applies itself at start. It marks every notification that
   exists as already taken: nothing old is pushed.
2. In `.env`: `PUSH_PROVIDER=expo`, then `docker compose up -d`. The app config
   (`GET /v1/app/config`) then says `push: true`, and the phone app starts
   asking people for permission. Leave it empty until the phone app with push
   is in the stores: with it empty nothing is sent and nothing waits.
3. The worker needs outbound HTTPS to `exp.host`
   (`docker compose exec worker wget -qO- https://exp.host/ >/dev/null && echo ok`).
4. The credentials Apple and Google ask for are not on this server: they are
   the Expo project's (`eas credentials`: the Android FCM V1 service account
   key, the iOS push key). If they are missing or revoked, the worker's log
   says `push: the push credentials are refused` and the alerts chat gets one
   message an hour until they are fixed.

**Checking.** `docker compose exec api makonbook push test student <client id>`
writes a test notification for a person (`teacher <id>`, or `parent <the
child's client id>`); it arrives within seconds on every phone they are signed
in on. `docker compose logs worker | grep push:` shows each pass that did
something (`taken`, `deliveries`, `sent`, `failed`). In the database:
`push_devices` (who has a phone registered; `disabled_at` when Apple or Google
said the token is gone), `push_deliveries` (one row per notification and
phone, `status` and `last_error`).

**The night.** `PUSH_QUIET_HOURS=22:00-07:00` (Tashkent time): what can wait
comes at 07:00, Arena challenges and messages are dropped, and what would be
too late by then ("exam in an hour") comes anyway. Each person can switch the
quiet hours off for themselves in the app. `off` for none.

**Enhanced security** (optional): with it switched on for the Expo project
(expo.dev → the account's access tokens), nobody can push to the app's users
with a leaked token alone; put the access token in `EXPO_ACCESS_TOKEN`.

## Accounts: sign-up, SMS codes, Google (spec 21)

The web app (sat.makonbook.uz) lets anyone sign up as a student (first an
email code or Google, then an SMS code for the phone), reset a password with a
code sent by SMS, and sign in with Google, a phone or an email. Each part is off
until its settings are in `.env`; `/v1/app/config` tells the web which are on
(`signup`, `google`). Phone + password login works as before either way.

**SMS.** Sign-up, proving a phone and password reset need it. Two gateways:
PlayMobile (smsxabar.uz), the one the old MakonBook sends its codes through,
or Eskiz.uz.

*PlayMobile, as the old MakonBook:*

1. From the old app's `.env`, copy into this `.env`: `PLAYMOBILE_LOGIN`,
   `PLAYMOBILE_PASSWORD` (a secret), `PLAYMOBILE_ORIGINATOR`, and, when set
   there, `PLAYMOBILE_VERIFICATION_TEMPLATE_ID` and
   `PLAYMOBILE_VERIFICATION_TEMPLATE_VARIABLE` (the template approved for
   codes) and `PLAYMOBILE_API_URL`. Leave out `PLAYMOBILE_TEMPLATE_ID`: that
   one is the old app's logins-and-passwords template.
   The text says SATMAKON: `SATMAKON: Your verification code for SATMAKON is
   {code}` (`SMS_TEXT`). PlayMobile sends only texts and templates it
   approved, so have this one approved (as a text, or as a template whose id
   goes in `PLAYMOBILE_VERIFICATION_TEMPLATE_ID`; a template's own text is
   what is sent, whatever `SMS_TEXT` says). Until then the old app's approved
   text keeps codes going:
   `SMS_TEXT=MakonBook: Your verification code for MakonBook is {code}`. The
   sender name above the message is `PLAYMOBILE_ORIGINATOR` (`SATMAKON`).
2. `SMS_PROVIDER=playmobile`, then `docker compose up -d`.
3. Check it: `docker compose run --rm api sms test +998901234567` (your own
   number) sends a code the way sign-up does and says what PlayMobile was
   given. A wrong login says `status 401`. "Took the SMS" means PlayMobile
   accepted it, not that it arrived: a text it hasn't approved is accepted and
   then dropped without a word, so check the phone. If nothing comes within a
   minute, the text isn't approved yet: put the old app's text in `SMS_TEXT`
   (above), `docker compose up -d`, and try again.

*Eskiz.uz:*

1. Eskiz account (my.eskiz.uz): a company account with a balance. Ask Eskiz
   for a **sender name** (alpha name, e.g. `SATMAKON`; until it is approved
   the account sends as `4546`) and get the **message template** approved:
   Eskiz sends only approved texts, so the exact text of `SMS_TEXT` (with the
   code where `{code}` is) must be the approved one.
2. In `.env`: `SMS_PROVIDER=eskiz`, `ESKIZ_EMAIL`, `ESKIZ_PASSWORD` (the
   account's; a secret), `ESKIZ_FROM` (the approved sender name, or `4546`),
   `SMS_TEXT` (the approved text, with `{code}`). `docker compose up -d`.
3. Try it: `docker compose run --rm api sms test +998901234567`, then sign up
   on the web with your own number.

A failed send shows in `docker compose logs api | grep -i -e playmobile -e eskiz`;
the person is told to try again.

Limits: one code a minute and 5 a day per number, 20 an hour per network
(behind the edge nginx, so `TRUST_PROXY=true` must stay). Each code costs an
SMS; a reset for a number nobody signs in with sends nothing.

**Email (SMTP).** Sign-up starts with an email code (or Google): with neither,
there is no sign-up (`signup: false`), only password reset.

- **Google Workspace** (if makonbook.uz mail is on Workspace): make a mailbox
  such as `no-reply@makonbook.uz`, turn on 2-step verification for it and
  create an **app password**; then `SMTP_HOST=smtp.gmail.com`,
  `SMTP_PORT=587`, `SMTP_USERNAME=no-reply@makonbook.uz`,
  `SMTP_PASSWORD=<the app password>`. Gmail sends about 2,000 messages a day
  per mailbox. For more, or without a mailbox password, use the Workspace
  **SMTP relay** service (Admin console → Apps → Google Workspace → Gmail →
  Routing → SMTP relay service; allow the VPS's IP address, require TLS):
  `SMTP_HOST=smtp-relay.gmail.com`, `SMTP_PORT=587`, no username.
- Any other provider works the same: port 587 needs STARTTLS, 465 is TLS from
  the start.
- `MAIL_FROM="SATMAKON <no-reply@makonbook.uz>"` (the address must be one the
  server may send as). Make sure makonbook.uz has SPF and DKIM for the
  provider, or the codes land in spam.
- `docker compose up -d`, then sign up on the web with your own address.
  Failures show in `docker compose logs api | grep -i smtp`.

**Google sign-in.**

1. Google Cloud console, a project for SATMAKON → **Google Auth Platform**
   (formerly APIs & Services → OAuth consent screen). **Branding:** app name
   **SATMAKON**, support email, logo if wanted, home page
   `https://sat.makonbook.uz`, privacy policy (and terms) links on that
   domain, authorized domain `makonbook.uz`. **Audience:** External, then
   *Publish app* (In production; while "Testing" only listed test users can
   sign in). The scopes are only `openid`, `email` and `profile`, which are
   non-sensitive: no scope verification; Google may still ask to verify the
   brand before the consent screen shows the name and logo.
2. **Clients → Create client → Web application**: authorized JavaScript
   origin `https://sat.makonbook.uz`, **authorized redirect URI
   `https://sat.makonbook.uz/v1/auth/google/callback`** (exactly). Copy the
   client ID and secret.
3. In `.env`: `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET` (a secret),
   `WEB_ORIGIN=https://sat.makonbook.uz`. `docker compose up -d`.

The edge nginx block of sat.makonbook.uz (in makonbook-web's `deploy/`) sends
`/v1/` to this API, so the callback is on the web's own origin. To turn Google
off, empty the two `GOOGLE_*` settings.

**The phone app and Google or Telegram**: nothing to set. The app starts the
same sign-ins with `return=app` and the callbacks answer a page that opens it
(`makonbookmobile://…`); the redirect URIs at Google and Telegram stay as they
are. The app finds this origin in `/v1/app/config` (`web_origin`).

**Sign in with Apple** (the phone app on iPhones; Apple requires it beside
Google and Telegram). In the Apple Developer account, turn on the *Sign in
with Apple* capability for the App ID `uz.makonbook.app` (the iOS build then
carries the entitlement). In `.env`: `APPLE_CLIENT_ID=uz.makonbook.app`,
`docker compose up -d`. Signing in needs no key: the app sends Apple's signed
identity token and the API checks it against Apple's published keys. To turn
it off, empty the setting; the app hides the button.

**Apple's key, for deleted accounts** (spec 21.9; Apple asks for it in its
review). When someone deletes their account, the server also ends their Sign
in with Apple at Apple. That needs a key only the owner of the Apple Developer
account (or an admin of it) can make:

1. https://developer.apple.com/account → *Certificates, Identifiers &
   Profiles* → **Keys** → **+**.
2. Name it, for example `SATMAKON sign in`. Tick **Sign in with Apple** →
   **Configure** → *Primary App ID*: `uz.makonbook.app` → *Save* → *Continue* →
   *Register*.
3. **Download** the file `AuthKey_XXXXXXXXXX.p8`. Apple gives it **once**: keep
   a copy where the school keeps its passwords. The ten letters and digits in
   its name are the **Key ID** (the page shows it too).
4. The **Team ID**: https://developer.apple.com/account → *Membership
   details*, also ten letters and digits.
5. Copy the file to the server, and turn it into one line there:
   `base64 -w0 AuthKey_XXXXXXXXXX.p8`. In `.env`:

   ```
   APPLE_TEAM_ID=<Team ID>
   APPLE_KEY_ID=<Key ID>
   APPLE_PRIVATE_KEY=<the line base64 printed>
   ```

   All three or none; the key is a secret. Delete the file from the server
   (`shred -u`), then `docker compose up -d`.

`docker compose logs api worker | grep -i apple` must not say
`APPLE_PRIVATE_KEY can't be used`. Set the key **before** the phone app with
Sign in with Apple is released: only sign-ins after that leave what revoking
needs (the app can also send a new code with the deletion). Without the key
everything works as before, and the log says `an account was deleted without
revoking its Sign in with Apple`. What Apple refuses for the moment is tried
again by the worker for about three weeks; what still waits:

```bash
docker exec db psql -U postgres -d makonbook_api -c \
  "SELECT id, tries, next_at, created_at FROM apple_revocations ORDER BY id;"
```

At Apple there is one permission for each person and app, and revoking ends it as a whole. So when someone deletes their
account and signs in with Apple again before the worker came by (a minute; longer while Apple is out of reach), the old one is no longer
revoked: the new account's deletion does it. Only a sign-in in the same second as the worker's call can still be ended; the
person then signs in once more.

The tokens are stored as Apple gives them, so they are in the backups too. Without the key, which is only in `.env`, they are of
no use to anybody.

A key that leaked: *Revoke* it on the same page at Apple, make a new one, and
change the three lines.

**Telegram sign-in** (Telegram's OpenID Connect login; it can share the
person's verified phone, so no SMS is needed). A bot of its own, not the
alerts' bot (`TELEGRAM_BOT_TOKEN`) or the review bot.

1. In Telegram, @BotFather → `/newbot`: name **SATMAKON**, a username such as
   `SatMakonBot`; give it the SATMAKON logo (`/setuserpic`): people see the
   bot's name and picture when they approve the login.
2. Open the **@BotFather mini app** → the bot → **Login Widget**. Add the
   **Allowed URLs** `https://sat.makonbook.uz` and
   `https://sat.makonbook.uz/v1/auth/telegram/callback` (exactly). Copy the
   **Client ID** and **Client Secret** shown there. Leave the signing
   algorithm at RS256 (ES256 works too; EdDSA/ES256K don't allow the phone).
3. In `.env`: `TELEGRAM_CLIENT_ID=<client id>`,
   `TELEGRAM_CLIENT_SECRET=<client secret>` (a secret), and `WEB_ORIGIN`
   (`https://sat.makonbook.uz`, as for Google). `docker compose up -d`.
4. Try it: *Continue with Telegram* on the web.

The old settings `TELEGRAM_LOGIN_BOT_TOKEN`, `TELEGRAM_LOGIN_BOT_USERNAME` and
`TELEGRAM_LOGIN_WEBHOOK_SECRET` (the hash widget and the "share my number"
bot) aren't read any more: remove them from `.env`. If a webhook was
registered for that bot, remove it once with
`curl "https://api.telegram.org/bot<token>/deleteWebhook"`.

**Accounts without a phone.** People who sign up with an email or Google, or
decline sharing the phone in Telegram, have no phone until they add one (SMS
code or Telegram); until then practice and vocabulary answer
`phone_required`. Adding a number someone else has merges the two accounts.

**Who signed up.** Self-registered students are rows of `students` with
`source = 'self'` (ids −1000001 and down). When the office adds one of them in
HolliHop with the same phone, the next sync makes their account the HolliHop
student's (the run's stats list it under `linked`); nothing to do. If the
office gives that phone to someone **already** in HolliHop, the HolliHop issues
page shows *Phone number of a web account*: correct the number in HolliHop if
it is wrong; if it really is the same person, the two accounts must be merged
by hand (ask a developer).

```bash
docker exec db psql -U postgres -d makonbook_api -c \
  "SELECT count(*) FILTER (WHERE source = 'self') AS registered FROM students;"
```

## Everyday operations

| Task | Command (in `/opt/makonbook-api`) |
|---|---|
| Logs | `docker compose logs -f api` / `worker` |
| Someone forgot their password | On the web: *Forgot your password?* (a code by SMS). Or back to the default: `docker compose run --rm api reset-password student <client id>` |
| Who can use the admin panel | `docker compose run --rm api admin list` |
| Sync now | `docker compose run --rm api sync incremental` |
| Sync blocked by the mass-change guard, change is real | `docker compose run --rm api sync full --allow-mass-change` |
| Migration state | `docker compose run --rm api migrate status` |
| Practice tests and their review progress | `docker compose run --rm api practice list` |
| Publish approved tests now (the worker does it every 5 minutes) | `docker compose run --rm api practice publish` |
| Load the word lists (folder with `words.jsonl` or `words.csv`, and `images/`) | `docker compose run --rm -v /opt/vocab:/vocab:ro api vocab import /vocab` |
| Load or update the roadmaps' curriculum (below) | `docker compose run --rm -v /opt/curriculum:/curriculum:ro api curriculum import /curriculum` |
| How well the bank covers the roadmaps | `docker compose run --rm api curriculum coverage` |
| Which universities have a logo, and the file name each takes | `docker compose run --rm api curriculum logos` |
| Review bot: what it did | `docker compose logs --tail 100 bot` |
| Draw a question picture | `docker compose run --rm -v /tmp:/out api practice picture DAY3 english-m2-04 fix /out/q.png` |
| Test the app as a real teacher and student | `/opt/makonbook-api/test-accounts.sh` (below) |
| Stop / start | `docker compose stop` / `docker compose up -d` |

**Testing with real accounts.** `deploy/test-accounts.sh` (copy it once:
`scp deploy/test-accounts.sh root@makonbook.uz:/opt/makonbook-api/`, then
`chmod 700` it) picks a teacher who teaches a group now and a student of that
group, both free (never used the app, or put back with `reset-password`), and prints their phone numbers and default
passwords. Test in the app, then type `done` (or press Ctrl+C): it deletes the
password, username and sessions the test gave them, the student's practice
attempts and roadmap level checks and homework, and parent sign-ins and reports made with the student's code during
the test, so both are as they were. (The student's parent code itself stays: it
never changes.) Attendance marks made while
testing are real and stay; the script says if there were any. To borrow
particular people: `TEST_TEACHER_ID=… TEST_STUDENT_ID=… ./test-accounts.sh`.

The shared `db` container is its own Compose project, `/opt/sat-makon/postgres`.
Restarting it briefly interrupts every site; `down -v` there would delete every
database.
