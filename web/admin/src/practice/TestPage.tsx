import { BookOpenCheck, CheckCheck, ClipboardCheck } from "lucide-react";
import { Link, useNavigate, useParams } from "react-router";

import {
  useApproveTest,
  usePracticeTest,
  useSetExamVariant,
  type QuestionSummary,
} from "../api/hooks";
import { ErrorNotice, Loading, Notice, PageIcon } from "../components/ui";
import { AlsoIn, RiskChip, StatusChip, SUBJECT } from "./common";

// One test, module by module, worst questions marked.
export function PracticeTestPage() {
  const { code = "" } = useParams();
  const test = usePracticeTest(code);
  const approveAll = useApproveTest(code);
  const variant = useSetExamVariant(code);
  const navigate = useNavigate();

  if (test.isPending) return <Loading />;
  if (test.isError)
    return <ErrorNotice error={test.error} title="Couldn’t load this test" />;
  const t = test.data;

  const groups: { title: string; rows: QuestionSummary[] }[] = [];
  for (const q of t.slots) {
    const title = `${SUBJECT[q.subject] ?? q.subject} · Module ${q.position?.module}`;
    const g = groups[groups.length - 1];
    if (g && g.title === title) g.rows.push(q);
    else groups.push({ title, rows: [q] });
  }

  const toGo = t.questions - t.approved;
  const done = approveAll.data;
  const count = (n: number) => `${n} ${n === 1 ? "question" : "questions"}`;
  const askApproveAll = () =>
    window.confirm(
      `Apply the AI’s fixes and approve ${toGo === 1 ? "the question" : `the ${toGo} questions`} of ${t.title} still in review?\n\n` +
        "Each one gets the AI’s fix without anyone reading it, and is approved in your name. " +
        "Questions you already edited are approved as they are. " +
        "The ones the AI has no fix for, or asks a person to look at, stay in review.\n\n" +
        (t.exam
          ? "It stays an exam variant: students never get it."
          : "Once every question is approved the test is published for students."),
    ) && approveAll.mutate();
  const askVariant = () =>
    window.confirm(
      t.exam
        ? `Give ${t.title} back to practice?\n\nIts questions return to the bank, and once they are all approved students get it as a mock test.`
        : `Keep ${t.title} for exams?\n\nStudents never get it as a mock test, and its questions leave the question bank, homework draws and the Arena for good. Only a test students never had, with no question in another test, can be one.`,
    ) && variant.mutate(!t.exam);

  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <div className="small">
            <Link to="/practice">Practice tests</Link>
          </div>
          <h1>
            <PageIcon icon={BookOpenCheck} />
            {t.title}</h1>
          <p className="muted">
            {t.exam && (
              <span className="chip accent" style={{ marginRight: 8 }}>
                Exam variant
              </span>
            )}
            {t.approved}/{t.questions} approved · {t.red} red, {t.yellow} yellow
            to go ·{" "}
            {t.exam
              ? "kept for mid-term and final exams, never published to students"
              : t.published > 0
              ? `students have version ${t.published}${t.open ? "" : "; a new one is published once every question is approved again"}`
              : t.open
                ? "publishing for students within a few minutes"
                : "locked until every question is approved"}
          </p>
        </div>
        <div className="toolbar">
          {(t.exam || t.published === 0) && (
            <button
              className="btn secondary"
              disabled={variant.isPending}
              onClick={askVariant}
            >
              <ClipboardCheck size={16} aria-hidden />
              {t.exam ? "Back to practice" : "Use as an exam variant"}
            </button>
          )}
          {toGo > 0 && (
            <button
              className="btn"
              disabled={approveAll.isPending}
              onClick={askApproveAll}
            >
              <CheckCheck size={16} aria-hidden />
              {approveAll.isPending
                ? "Approving…"
                : "Apply AI fixes and approve all"}
            </button>
          )}
        </div>
      </div>
      {variant.isError && (
        <ErrorNotice
          error={variant.error}
          title={t.exam ? "Still an exam variant" : "Not made an exam variant"}
        />
      )}
      {approveAll.isError && (
        <ErrorNotice
          error={approveAll.error}
          title="Couldn’t approve the questions"
        />
      )}
      {done && (
        <Notice
          tone={done.left.length > 0 ? "warning" : "success"}
          title={
            done.approved === 0
              ? "Nothing could be approved"
              : `${count(done.approved)} approved${done.fixed > 0 ? `, ${done.fixed} of them with the AI’s fix applied` : ""}`
          }
        >
          {done.left.length === 0 ? (
            "Every question of this test is approved."
          ) : (
            <>
              {count(done.left.length)} still{" "}
              {done.left.length === 1 ? "needs" : "need"} a person:
              <ul className="left-list">
                {done.left.map((l) => (
                  <li key={`${l.subject}-${l.module}-${l.position}`}>
                    <Link
                      to={`/practice/questions/${l.id}?test=${encodeURIComponent(t.code)}`}
                    >
                      {SUBJECT[l.subject] ?? l.subject} · Module {l.module} · #
                      {l.position}
                    </Link>{" "}
                    <span className="muted">{l.reason}</span>
                  </li>
                ))}
              </ul>
            </>
          )}
        </Notice>
      )}
      <div className="table-wrap">
        <table>
          <thead>
            <tr>
              <th className="num">#</th>
              <th>AI</th>
              <th>Question</th>
              <th>Status</th>
            </tr>
          </thead>
          <tbody>
            {groups.map((g) => [
              <tr key={g.title} className="group-row">
                <td colSpan={4}>{g.title}</td>
              </tr>,
              ...g.rows.map((q) => {
                const open = () =>
                  navigate(
                    `/practice/questions/${q.id}?test=${encodeURIComponent(t.code)}`,
                  );
                return (
                  <tr
                    key={`${q.position?.subject}-${q.position?.module}-${q.position?.position}`}
                    className="clickable"
                    tabIndex={0}
                    onClick={open}
                    onKeyDown={(e) =>
                      (e.key === "Enter" || e.key === " ") && open()
                    }
                  >
                    <td className="num faint">{q.position?.position}</td>
                    <td>
                      <RiskChip risk={q.ai_risk} />
                    </td>
                    <td>
                      <div className="clamp">
                        {q.preview || <span className="faint">(empty)</span>}
                      </div>
                      <AlsoIn places={q.places} test={t.code} />
                    </td>
                    <td>
                      <StatusChip status={q.status} />
                    </td>
                  </tr>
                );
              }),
            ])}
          </tbody>
        </table>
      </div>
    </div>
  );
}
