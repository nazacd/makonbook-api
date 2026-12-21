import { BookOpenCheck } from "lucide-react";
import { Link, useNavigate } from "react-router";

import { usePracticeTests } from "../api/hooks";
import { Empty, ErrorNotice, Loading, Stat, PageIcon } from "../components/ui";
import { num, t } from "../i18n";

// Every loaded test and how far its review has come. A test opens to
// students when every question in it is approved.
export function PracticeTestsPage() {
  const tests = usePracticeTests();
  const navigate = useNavigate();
  const list = tests.data?.tests ?? [];
  const sum = (k: "questions" | "approved" | "red" | "yellow") =>
    list.reduce((n, x) => n + x[k], 0);

  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>
            <PageIcon icon={BookOpenCheck} />
            {t("Practice tests")}</h1>
          <p className="muted">
            {t("Reviewed by the AI, loaded from the question bank. A test opens to students once every question in it is approved.")}
          </p>
        </div>
        <Link className="btn" to="/practice/queue">
          {t("Questions to fix")}
        </Link>
      </div>

      {tests.isPending ? (
        <Loading />
      ) : tests.isError ? (
        <ErrorNotice error={tests.error} />
      ) : list.length === 0 ? (
        <div className="table-wrap">
          <Empty>
            {t("No tests loaded yet. On the server: {command} (see DEPLOY.md).", { command: "makonbook practice import" })}
          </Empty>
        </div>
      ) : (
        <>
          <div className="stats">
            <Stat value={list.length} label={t("Tests")} />
            <Stat
              value={list.filter((x) => x.open).length}
              label={t("Open to students")}
            />
            <Stat value={sum("red")} label={t("Red questions to decide")} />
            <Stat value={sum("yellow")} label={t("Yellow questions to check")} />
            <Stat
              value={sum("approved")}
              label={t("Approved of {total}", { total: num(sum("questions")) })}
            />
          </div>
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>{t("Test")}</th>
                  <th>{t("Approved|count")}</th>
                  <th className="num">{t("Red|count")}</th>
                  <th className="num">{t("Yellow|count")}</th>
                  <th className="num">{t("Shared")}</th>
                  <th>{t("Students")}</th>
                </tr>
              </thead>
              <tbody>
                {list.map((x) => {
                  const open = () => navigate(`/practice/tests/${x.code}`);
                  return (
                    <tr
                      key={x.code}
                      className="clickable"
                      tabIndex={0}
                      onClick={open}
                      onKeyDown={(e) =>
                        (e.key === "Enter" || e.key === " ") && open()
                      }
                      aria-label={t("{name}: open", { name: x.code })}
                    >
                      <td>
                        <b>{x.title}</b>
                      </td>
                      <td>
                        <div className="progress" aria-hidden>
                          <span
                            style={{
                              width: `${(100 * x.approved) / Math.max(1, x.questions)}%`,
                            }}
                          />
                        </div>
                        <span className="small muted tabular">
                          {x.approved}/{x.questions}
                        </span>
                      </td>
                      <td className="num">
                        {x.red || <span className="faint">0</span>}
                      </td>
                      <td className="num">
                        {x.yellow || <span className="faint">0</span>}
                      </td>
                      <td
                        className="num"
                        title={t("Questions other tests use too: fixing one fixes it everywhere")}
                      >
                        {x.shared || <span className="faint">0</span>}
                      </td>
                      <td>
                        {x.published > 0 ? (
                          <span
                            className={`chip ${x.open ? "success" : "plain"}`}
                            title={
                              x.open
                                ? t("Students have this version")
                                : t("Students keep this version until the test is approved again")
                            }
                          >
                            {t("Open, v{version}", { version: x.published })}
                          </span>
                        ) : x.open ? (
                          <span
                            className="chip plain"
                            title={t("Published within a few minutes")}
                          >
                            {t("Publishing")}
                          </span>
                        ) : (
                          <span className="chip plain">{t("Locked")}</span>
                        )}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        </>
      )}
    </div>
  );
}
