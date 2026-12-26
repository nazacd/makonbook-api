import { PlacementPage } from "./pages/Placement";
import {
  MutationCache,
  QueryCache,
  QueryClient,
  QueryClientProvider,
} from "@tanstack/react-query";
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { createBrowserRouter, Navigate } from "react-router";
import { RouterProvider } from "react-router/dom";

import { ApiError } from "./api/client";
import { meKey } from "./api/hooks";
import { reloadForNewVersion, RouteError } from "./components/RouteError";
import { ready, useLang } from "./i18n";
import { Home, Shell } from "./components/Shell";
import { AccessPage } from "./pages/Access";
import { ActivityPage } from "./pages/Activity";
import { ArenaPage } from "./pages/Arena";
import { CorrectionsPage } from "./pages/Corrections";
import { IssuesPage } from "./pages/Issues";
import { LessonsPage } from "./pages/Lessons";
import { ParentsPage } from "./pages/Parents";
import { ProfilePage } from "./pages/Profile";
import { RatingCalendarsPage } from "./pages/RatingCalendars";
import { RatingMissedPage } from "./pages/RatingMissed";
import { RatingSettingsPage } from "./pages/RatingSettings";
import { RatingWeeksPage } from "./pages/RatingWeeks";
import { SessionPage } from "./pages/Session";
import { SetupPage } from "./pages/Setup";
import { TermGradesPage } from "./pages/TermGrades";
import { MakoReportsPage } from "./pages/MakoReports";
import { ReportsPage } from "./pages/Reports";
import { WritesPage } from "./pages/Writes";
import "@fontsource-variable/nunito/wght.css";
import "./styles.css";

// Any 401 means the session ended (signed out elsewhere, access removed,
// 12 hours passed): back to the sign-in screen.
function onError(error: unknown) {
  if (error instanceof ApiError && error.status === 401) {
    queryClient.setQueryData(meKey, null);
  }
}

const queryClient = new QueryClient({
  queryCache: new QueryCache({ onError }),
  mutationCache: new MutationCache({ onError }),
  defaultOptions: {
    queries: {
      retry: (count, error) =>
        !(
          error instanceof ApiError &&
          error.status > 0 &&
          error.status < 500
        ) && count < 2,
      refetchOnWindowFocus: true,
    },
  },
});

// A CSS or module preload that fails after a deploy: load the new version.
window.addEventListener("vite:preloadError", (event) => {
  if (reloadForNewVersion()) event.preventDefault();
});

const router = createBrowserRouter([
  // A SATMAKON account's setup link (spec 13.2): no session needed.
  { path: "setup", element: <SetupPage />, errorElement: <RouteError /> },
  {
    element: <Shell />,
    errorElement: <RouteError />,
    children: [
      { index: true, element: <Home /> },
      // The signed-in person's own page, for every role (spec 44).
      { path: "profile", element: <ProfilePage /> },
      { path: "lessons", element: <LessonsPage /> },
      { path: "sessions/:id", element: <SessionPage /> },
      { path: "corrections", element: <CorrectionsPage /> },
      { path: "writes", element: <WritesPage /> },
      { path: "issues", element: <IssuesPage /> },
      { path: "data-quality", element: <Navigate to="/issues" replace /> },
      { path: "parents", element: <ParentsPage /> },
      { path: "placement", element: <PlacementPage /> },
      { path: "activity", element: <ActivityPage /> },
      { path: "rating", element: <Navigate to="/rating/missed" replace /> },
      { path: "rating/calendars", element: <RatingCalendarsPage /> },
      { path: "rating/missed", element: <RatingMissedPage /> },
      { path: "rating/weeks", element: <RatingWeeksPage /> },
      { path: "rating/settings", element: <RatingSettingsPage /> },
      { path: "term-grades", element: <TermGradesPage /> },
      {
        path: "exams",
        lazy: async () => ({
          Component: (await import("./exams/ExamsPage")).ExamsPage,
        }),
      },
      {
        path: "grades",
        lazy: async () => ({
          Component: (await import("./exams/Grades")).GradesPage,
        }),
      },
      {
        path: "grades/rules",
        lazy: async () => ({
          Component: (await import("./exams/Grades")).GradeRulesPage,
        }),
      },
      {
        path: "exams/to-do",
        lazy: async () => ({
          Component: (await import("./exams/ToDo")).ToDoPage,
        }),
      },
      {
        path: "exams/rechecks",
        lazy: async () => ({
          Component: (await import("./exams/Rechecks")).RechecksPage,
        }),
      },
      {
        path: "exams/tests",
        lazy: async () => ({
          Component: (await import("./exams/Tests")).TestsPage,
        }),
      },
      {
        path: "exams/tests/:id",
        lazy: async () => ({
          Component: (await import("./exams/TestReview")).TestReviewPage,
        }),
      },
      {
        path: "exams/sessions/:id",
        lazy: async () => ({
          Component: (await import("./exams/SessionPage")).ExamSessionPage,
        }),
      },
      {
        path: "exams/:id",
        lazy: async () => ({
          Component: (await import("./exams/ExamPage")).ExamPage,
        }),
      },
      // The courses' flows and delays (spec 42.6), the courses right.
      {
        path: "courses",
        lazy: async () => ({
          Component: (await import("./courses/DelaysPage")).DelaysPage,
        }),
      },
      {
        path: "courses/reviews",
        lazy: async () => ({
          Component: (await import("./courses/ReviewsPage")).ReviewsPage,
        }),
      },
      {
        path: "courses/groups/:id",
        lazy: async () => ({
          Component: (await import("./courses/GroupPage")).CourseGroupPage,
        }),
      },
      // Teachers' homework (spec 46.10): the homework right, its imports the
      // homework_costs right.
      {
        path: "homework",
        lazy: async () => ({
          Component: (await import("./homework/GroupsPage")).HomeworkGroupsPage,
        }),
      },
      {
        path: "homework/imports",
        lazy: async () => ({
          Component: (await import("./homework/ImportsPage")).HomeworkImportsPage,
        }),
      },
      { path: "support", element: <Navigate to="/support/teachers" replace /> },
      {
        path: "support/teachers",
        lazy: async () => ({
          Component: (await import("./support/TeachersPage")).SupportTeachersPage,
        }),
      },
      {
        path: "support/teachers/:id",
        lazy: async () => ({
          Component: (await import("./support/TeacherPage")).SupportTeacherPage,
        }),
      },
      {
        path: "support/lessons",
        lazy: async () => ({
          Component: (await import("./support/LessonsPage")).SupportLessonsPage,
        }),
      },
      // The homework checks, the parent alerts and the clashes (spec 43).
      {
        path: "support/checks",
        lazy: async () => ({
          Component: (await import("./support/ChecksPage")).SupportChecksPage,
        }),
      },
      {
        path: "support/checks/:id",
        lazy: async () => ({
          Component: (await import("./support/ChecksPage")).SupportCheckPage,
        }),
      },
      {
        path: "support/alerts",
        lazy: async () => ({
          Component: (await import("./support/AlertsPage")).SupportAlertsPage,
        }),
      },
      {
        path: "support/clashes",
        lazy: async () => ({
          Component: (await import("./support/ClashesPage")).SupportClashesPage,
        }),
      },
      {
        path: "support/topics",
        lazy: async () => ({
          Component: (await import("./support/TopicsPage")).SupportTopicsPage,
        }),
      },
      // The school's statistics (spec 38), the school right.
      {
        path: "school",
        lazy: async () => ({
          Component: (await import("./school/SchoolPage")).SchoolPage,
        }),
      },
      // The school's employees (spec 44), the staff right.
      {
        path: "employees",
        lazy: async () => ({
          Component: (await import("./staff/EmployeesPage")).EmployeesPage,
        }),
      },
      // Departments, regions and branches (spec 38.5), for both statistics.
      {
        path: "school/branches",
        lazy: async () => ({
          Component: (await import("./school/BranchesPage")).BranchesPage,
        }),
      },
      // SAT results (spec 37): the statistics load on first visit.
      {
        path: "results",
        lazy: async () => ({
          Component: (await import("./results/StatsPage")).SatStatsPage,
        }),
      },
      {
        path: "results/teachers/:id",
        lazy: async () => ({
          Component: (await import("./results/TeacherPage")).SatTeacherPage,
        }),
      },
      {
        path: "results/bonuses",
        lazy: async () => ({
          Component: (await import("./results/BonusesPage")).SatBonusesPage,
        }),
      },
      {
        path: "results/certificates",
        lazy: async () => ({
          Component: (await import("./results/CertificatesPage"))
            .SatCertificatesPage,
        }),
      },
      {
        path: "results/certificates/:id",
        lazy: async () => ({
          Component: (await import("./results/CertificatePage"))
            .SatCertificatePage,
        }),
      },
      {
        path: "results/settings",
        lazy: async () => ({
          Component: (await import("./results/SettingsPage")).SatSettingsPage,
        }),
      },
      { path: "reports", element: <ReportsPage /> },
      { path: "reports/mako", element: <MakoReportsPage /> },
      { path: "arena", element: <ArenaPage /> },
      { path: "access", element: <AccessPage /> },
      // Practice pages load on first visit: the editor's math and text
      // libraries are large, and branch admins never need them.
      {
        path: "practice",
        lazy: async () => ({
          Component: (await import("./practice/TestsPage")).PracticeTestsPage,
        }),
      },
      {
        path: "practice/queue",
        lazy: async () => ({
          Component: (await import("./practice/QueuePage")).PracticeQueuePage,
        }),
      },
      {
        path: "practice/tests/:code",
        lazy: async () => ({
          Component: (await import("./practice/TestPage")).PracticeTestPage,
        }),
      },
      {
        path: "practice/questions/:id",
        lazy: async () => ({
          Component: (await import("./practice/QuestionPage"))
            .PracticeQuestionPage,
        }),
      },
      {
        path: "competitions",
        lazy: async () => ({
          Component: (await import("./competitions/CompetitionsPage"))
            .CompetitionsPage,
        }),
      },
      {
        path: "competitions/:id",
        lazy: async () => ({
          Component: (await import("./competitions/CompetitionPage"))
            .CompetitionPage,
        }),
      },
      { path: "*", element: <Home /> },
    ],
  },
]);

// Choosing another language draws every page again in it (src/i18n): the
// pages' own state starts over, the data stays in the query cache.
function App() {
  const lang = useLang();
  return <RouterProvider key={lang} router={router} />;
}

// Russian and Uzbek wait for their dictionaries, so the first page is drawn in its language.
void ready().finally(() =>
  createRoot(document.getElementById("root")!).render(
    <StrictMode>
      <QueryClientProvider client={queryClient}>
        <App />
      </QueryClientProvider>
    </StrictMode>,
  ),
);
