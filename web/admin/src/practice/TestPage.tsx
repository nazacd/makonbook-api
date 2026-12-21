import { BookOpenCheck, CheckCheck } from "lucide-react";
import { Link, useNavigate, useParams } from "react-router";

import {
  useApproveTest,
  usePracticeTest,
  type QuestionSummary,
} from "../api/hooks";
import { ErrorNotice, Loading, Notice, PageIcon } from "../components/ui";
import { num, t, tn } from "../i18n";
import { AlsoIn, RiskChip, StatusChip, subjectName } from "./common";

// One test, module by module, worst questions marked.
export function PracticeTestPage() {
  const { code = "" } = useParams();
  const query = usePracticeTest(code);
  const approveAll = useApproveTest(code);
  const navigate = useNavigate();

  if (query.isPending) return <Loading />;
  if (query.isError)
    return <ErrorNotice error={query.error} title={t("Couldn’t load this test")} />;
  const test = query.data;

  const groups: { title: string; rows: QuestionSummary[] }[] = [];
  for (const q of test.slots) {
    const title = t("{subject}, module {module}", { subject: subjectName(q.subject), module: q.position?.module ?? "" });
    const g = groups[groups.length - 1];
    if (g && g.title === title) g.rows.push(q);
    else groups.push({ title, rows: [q] });
  }

  const toGo = test.questions - test.approved;
  const done = approveAll.data;
  const askApproveAll = () =>
    window.confirm(
      [
        tn(toGo, "Apply the AI’s fixes and approve the question of {title} still in review?", "Apply the AI’s fixes and approve the {n} questions of {title} still in review?", { title: test.title }),
        t("Each one gets the AI’s fix without anyone reading it, and is approved in your name. Questions you already edited are approved as they are. The ones the AI has no fix for, or asks a person to look at, stay in review."),
        t("Once every question is approved the test is published for students."),
      ].join("\n\n"),
    ) && approveAll.mutate();

  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <div className="small">
            <Link to="/practice">{t("Practice tests")}</Link>
          </div>
          <h1>
            <PageIcon icon={BookOpenCheck} />
            {test.title}</h1>
          <p className="muted">
            {t("{approved}/{total} approved, {red} red and {yellow} yellow to go.", { approved: test.approved, total: test.questions, red: test.red, yellow: test.yellow })}{" "}
            {test.published > 0
              ? test.open
                ? t("Students have version {version}.", { version: test.published })
                : t("Students have version {version}; a new one is published once every question is approved again.", { version: test.published })
              : test.open
                ? t("Publishing for students within a few minutes.")
                : t("Locked until every question is approved.")}
          </p>
        </div>
        <div className="toolbar">
          {toGo > 0 && (
            <button
              className="btn"
              disabled={approveAll.isPending}
              onClick={askApproveAll}
            >
              <CheckCheck size={16} aria-hidden />
              {approveAll.isPending
                ? t("Approving…")
                : t("Apply AI fixes and approve all")}
            </button>
          )}
        </div>
      </div>
      {approveAll.isError && (
        <ErrorNotice
          error={approveAll.error}
          title={t("Couldn’t approve the questions")}
        />
      )}
      {done && (
        <Notice
          tone={done.left.length > 0 ? "warning" : "success"}
          title={
            done.approved === 0
              ? t("Nothing could be approved")
              : done.fixed > 0
                ? tn(done.approved, "{n} question approved, {fixed} of them with the AI’s fix applied", "{n} questions approved, {fixed} of them with the AI’s fix applied", { fixed: num(done.fixed) })
                : tn(done.approved, "{n} question approved", "{n} questions approved")
          }
        >
          {done.left.length === 0 ? (
            t("Every question of this test is approved.")
          ) : (
            <>
              {tn(done.left.length, "{n} question still needs a person:", "{n} questions still need a person:")}
              <ul className="left-list">
                {done.left.map((l) => (
                  <li key={`${l.subject}-${l.module}-${l.position}`}>
                    <Link
                      to={`/practice/questions/${l.id}?test=${encodeURIComponent(test.code)}`}
                    >
                      {t("{subject}, module {module}, #{position}", { subject: subjectName(l.subject), module: l.module, position: l.position })}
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
              <th>{t("AI")}</th>
              <th>{t("Question")}</th>
              <th>{t("Status")}</th>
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
                    `/practice/questions/${q.id}?test=${encodeURIComponent(test.code)}`,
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
                        {q.preview || <span className="faint">{t("(empty)")}</span>}
                      </div>
                      <AlsoIn places={q.places} test={test.code} />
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
