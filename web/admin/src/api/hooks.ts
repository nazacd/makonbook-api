import {
  keepPreviousData,
  useInfiniteQuery,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import { useEffect, useRef } from "react";

import { api, ApiError, call, CSRF, type Schemas } from "./client";

export type Profile = Schemas["AdminProfile"];
export type Lesson = Schemas["AdminLesson"];
export type Session = Schemas["AdminAttendanceSession"];
export type Mark = Session["marks"][number];
export type MarkState = Mark["state"];
export type WriteStatus = Schemas["WriteStatus"];
export type Access = Schemas["AdminAccess"];
export type AccessChange = Schemas["AdminAccessChange"];
export type Role = Schemas["AdminRole"];
export type Right = Schemas["AdminRight"];
export type PracticeTest = Schemas["PracticeTestSummary"];
export type QuestionSummary = Schemas["PracticeQuestionSummary"];
export type Question = Schemas["PracticeQuestion"];
export type QuestionEdit = Schemas["PracticeQuestionEdit"];
export type Figure = Schemas["PracticeFigure"];
export type ParentReport = Schemas["AdminParentReport"];

export const meKey = ["me"] as const;

/** The signed-in admin; null when signed out. */
export function useMe() {
  return useQuery({
    queryKey: meKey,
    queryFn: async (): Promise<Profile | null> => {
      const res = await api.GET("/v1/admin/me");
      if (res.response.status === 401) return null;
      return call(Promise.resolve(res));
    },
    staleTime: 5 * 60_000,
  });
}

/**
 * Who is signed in changed: the last person's data goes, and the new
 * profile (null: signed out) takes the place of the old one. The "me" query
 * itself is kept, not cleared: the shell is subscribed to it, and a cleared
 * query would take the new profile without the shell ever seeing it (the
 * page stayed on the sign-in form until a reload).
 */
function switchPerson(qc: ReturnType<typeof useQueryClient>, profile: Profile | null) {
  qc.removeQueries({ predicate: (q) => q.queryKey[0] !== meKey[0] });
  qc.setQueryData(meKey, profile);
}

export function useSignIn() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: {
      kind: SignInKind;
      login: string;
      password: string;
    }) => call(api.POST("/v1/admin/login", { params: { header: CSRF }, body })),
    onSuccess: (profile) => switchPerson(qc, profile),
  });
}

/** How one signs in: a HolliHop login, or a SATMAKON account (spec 13.2). */
export type SignInKind = "hollihop" | "satmakon";

/** Whom a setup link is for; a link that doesn't work answers 410. */
export function useSetupCheck(token: string) {
  return useQuery({
    queryKey: ["setup", token],
    queryFn: () =>
      call(
        api.POST("/v1/admin/setup/check", {
          params: { header: CSRF },
          body: { token },
        }),
      ),
    enabled: token !== "",
    retry: false,
    staleTime: Infinity,
  });
}

/** Sets a SATMAKON account's password from its setup link. */
export function useSetPassword() {
  return useMutation({
    mutationFn: (body: { token: string; password: string }) =>
      call(api.POST("/v1/admin/setup", { params: { header: CSRF }, body })),
  });
}

export function useSignOut() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () =>
      call(api.POST("/v1/admin/logout", { params: { header: CSRF } })),
    onSettled: () => switchPerson(qc, null),
  });
}

export function useLessons(date: string, officeId: number | undefined) {
  return useQuery({
    queryKey: ["lessons", date, officeId],
    queryFn: () =>
      call(
        api.GET("/v1/admin/lessons", {
          params: { query: { date, office_id: officeId } },
        }),
      ),
    placeholderData: keepPreviousData,
    refetchInterval: 30_000, // attendance fills in during lessons
  });
}

export function useSession(id: string) {
  return useQuery({
    queryKey: ["session", id],
    queryFn: () =>
      call(
        api.GET("/v1/admin/attendance/sessions/{id}", {
          params: { path: { id } },
        }),
      ),
    // While open, students are scanning.
    refetchInterval: (q) => (q.state.data?.status === "open" ? 5_000 : false),
  });
}

export function useSetMark(sessionId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({
      clientId,
      state,
    }: {
      clientId: number;
      state: "present" | "late" | "absent";
    }) =>
      call(
        api.PUT("/v1/admin/attendance/sessions/{id}/marks/{client_id}", {
          params: {
            header: CSRF,
            path: { id: sessionId, client_id: clientId },
          },
          body: { state },
        }),
      ),
    onSuccess: (session) => {
      qc.setQueryData(["session", sessionId], session);
      void qc.invalidateQueries({ queryKey: ["lessons"] });
      void qc.invalidateQueries({ queryKey: ["corrections"] });
      void qc.invalidateQueries({ queryKey: ["writes"] });
    },
  });
}

export function useCorrections(params: {
  from?: string;
  to?: string;
  teacherId?: number;
  officeId?: number;
}) {
  return useQuery({
    queryKey: ["corrections", params],
    queryFn: () =>
      call(
        api.GET("/v1/admin/reports/corrections", {
          params: {
            query: {
              from: params.from,
              to: params.to,
              teacher_id: params.teacherId,
              office_id: params.officeId,
            },
          },
        }),
      ),
    placeholderData: keepPreviousData,
  });
}

export function useWrites(
  statuses: WriteStatus[],
  officeId: number | undefined,
) {
  return useQuery({
    queryKey: ["writes", statuses, officeId],
    queryFn: () =>
      call(
        api.GET("/v1/admin/hollihop/writes", {
          params: {
            query: { status: statuses.join(","), office_id: officeId },
          },
        }),
      ),
    placeholderData: keepPreviousData,
  });
}

export function useRetryWrite() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: number) =>
      call(
        api.POST("/v1/admin/hollihop/writes/{id}/retry", {
          params: { header: CSRF, path: { id } },
        }),
      ),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["writes"] }),
  });
}

/** Merges the web account holding a person's number into them (the merge_accounts right). */
export function useMergeWebAccount() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (issueId: number) =>
      call(
        api.POST("/v1/admin/data-quality/issues/{id}/merge", {
          params: { header: CSRF, path: { id: issueId } },
        }),
      ),
    onSettled: () => void qc.invalidateQueries({ queryKey: ["data-quality"] }),
  });
}

export function useDataQuality(officeId: number | undefined) {
  return useQuery({
    queryKey: ["data-quality", officeId],
    queryFn: () =>
      call(
        api.GET("/v1/admin/data-quality", {
          params: { query: { office_id: officeId } },
        }),
      ),
    placeholderData: keepPreviousData,
  });
}

export function useAccess(enabled: boolean) {
  return useQuery({
    queryKey: ["access"],
    queryFn: () => call(api.GET("/v1/admin/access")),
    enabled, // the access right only
  });
}

export function useAccessHistory(enabled: boolean) {
  return useQuery({
    queryKey: ["access", "history"],
    queryFn: () => call(api.GET("/v1/admin/access/history")),
    enabled,
  });
}

type Member = { type: "employee" | "teacher" | "account"; id: number };

/** A one-time setup link's token, from making an account or a new link. */
export type SetupLink = Schemas["AdminSetupLink"];

/** Makes a SATMAKON account with a role; answers its setup link. */
export function useCreateAccount() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: {
      username: string;
      name: string;
      role: Role;
      office_ids: number[];
    }) =>
      call(
        api.POST("/v1/admin/accounts", { params: { header: CSRF }, body }),
      ),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["access"] });
    },
  });
}

/** A new setup link for an account (a forgotten password). */
export function useNewSetupLink() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: number) =>
      call(
        api.POST("/v1/admin/accounts/{id}/setup", {
          params: { header: CSRF, path: { id } },
        }),
      ),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["access"], exact: true });
    },
  });
}

export function useGrant() {
  const qc = useQueryClient();
  return useMutation({
    // The API refuses a role above what the reader may give (role_protected).
    mutationFn: ({
      member,
      role,
      officeIds,
    }: {
      member: Member;
      role: Role;
      officeIds: number[];
    }) =>
      call(
        api.PUT("/v1/admin/access/{member_type}/{member_id}", {
          params: {
            header: CSRF,
            path: { member_type: member.type, member_id: member.id },
          },
          body: { role, office_ids: officeIds },
        }),
      ),
    onSuccess: (list) => {
      qc.setQueryData(["access"], list);
      void qc.invalidateQueries({ queryKey: ["access", "history"] });
    },
  });
}

export function useRevoke() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (member: Member) =>
      call(
        api.DELETE("/v1/admin/access/{member_type}/{member_id}", {
          params: {
            header: CSRF,
            path: { member_type: member.type, member_id: member.id },
          },
        }),
      ),
    onSuccess: (list) => {
      qc.setQueryData(["access"], list);
      void qc.invalidateQueries({ queryKey: ["access", "history"] });
    },
  });
}

export function useStaffSearch(q: string) {
  return useQuery({
    queryKey: ["staff", q],
    queryFn: () =>
      call(api.GET("/v1/admin/staff", { params: { query: { q } } })),
    enabled: q.trim().length >= 2,
    staleTime: 60_000,
    retry: false, // a person is waiting on the answer
  });
}

// ---- Practice tests (the practice right) ----

export function usePracticeTests() {
  return useQuery({
    queryKey: ["practice", "tests"],
    queryFn: () => call(api.GET("/v1/admin/practice/tests")),
  });
}

export function usePracticeTest(code: string) {
  return useQuery({
    queryKey: ["practice", "test", code],
    queryFn: () =>
      call(
        api.GET("/v1/admin/practice/tests/{code}", {
          params: { path: { code } },
        }),
      ),
  });
}

// Applies the AI's fixes to the test's questions still in review and
// approves them; the answer names what was left for a person.
export function useApproveTest(code: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () =>
      call(
        api.POST("/v1/admin/practice/tests/{code}/approval", {
          params: { header: CSRF, path: { code } },
        }),
      ),
    onSuccess: () => void qc.invalidateQueries({ queryKey: ["practice"] }),
  });
}

// Applies the AI's fixes and approves, test by test, every question still in
// review across all tests; the answer sums up what was approved and what a
// person must still look at, with the test each question belongs to.
export type LeftQuestion = {
  id: string;
  subject: string;
  module: number;
  position: number;
  reason: string;
  test: string;
};

export function useApproveAllTests() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async () => {
      const { tests } = await call(api.GET("/v1/admin/practice/tests"));
      const total = {
        tests: 0,
        approved: 0,
        fixed: 0,
        left: [] as LeftQuestion[],
      };
      for (const t of tests) {
        if (t.approved >= t.questions) continue;
        const res = await call(
          api.POST("/v1/admin/practice/tests/{code}/approval", {
            params: { header: CSRF, path: { code: t.code } },
          }),
        );
        total.tests += 1;
        total.approved += res.approved;
        total.fixed += res.fixed;
        total.left.push(...res.left.map((l) => ({ ...l, test: t.code })));
      }
      return total;
    },
    onSuccess: () => void qc.invalidateQueries({ queryKey: ["practice"] }),
  });
}

export type QueueFilter = {
  risk?: "red" | "yellow" | "green";
  status?: "draft" | "review" | "approved";
  subject?: "math" | "english";
  offset: number;
};

export function usePracticeQueue(f: QueueFilter) {
  return useQuery({
    queryKey: ["practice", "queue", f],
    queryFn: () =>
      call(
        api.GET("/v1/admin/practice/questions", {
          params: { query: { ...f, limit: 50 } },
        }),
      ),
    placeholderData: keepPreviousData,
  });
}

export function usePracticeQuestion(id: string) {
  return useQuery({
    queryKey: ["practice", "question", id],
    queryFn: () =>
      call(
        api.GET("/v1/admin/practice/questions/{id}", {
          params: { path: { id } },
        }),
      ),
    staleTime: Infinity, // an open editor must not be refreshed under the person's hands
    refetchOnWindowFocus: false,
  });
}

export function useSaveQuestion(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: QuestionEdit) =>
      call(
        api.PUT("/v1/admin/practice/questions/{id}", {
          params: { header: CSRF, path: { id } },
          body,
        }),
      ),
    onSuccess: (q) => {
      qc.setQueryData(["practice", "question", id], q);
      void qc.invalidateQueries({ queryKey: ["practice", "tests"] });
      void qc.invalidateQueries({ queryKey: ["practice", "test"] });
      void qc.invalidateQueries({ queryKey: ["practice", "queue"] });
    },
  });
}

export function useApproveQuestion(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: { version: number; approved: boolean }) =>
      call(
        api.POST("/v1/admin/practice/questions/{id}/approval", {
          params: { header: CSRF, path: { id } },
          body,
        }),
      ),
    onSuccess: (q) => {
      qc.setQueryData(["practice", "question", id], q);
      void qc.invalidateQueries({ queryKey: ["practice", "tests"] });
      void qc.invalidateQueries({ queryKey: ["practice", "test"] });
      void qc.invalidateQueries({ queryKey: ["practice", "queue"] });
    },
  });
}

export function useTaxonomy() {
  return useQuery({
    queryKey: ["practice", "taxonomy"],
    queryFn: () => call(api.GET("/v1/admin/practice/taxonomy")),
    staleTime: Infinity,
  });
}

// ---- Parents ----

export function useParentReports(
  status: "open" | "handled",
  officeId: number | undefined,
) {
  return useQuery({
    queryKey: ["parent-reports", status, officeId],
    queryFn: () =>
      call(
        api.GET("/v1/admin/parent-reports", {
          params: { query: { status, office_id: officeId } },
        }),
      ),
    placeholderData: keepPreviousData,
  });
}

export function useHandleParentReport() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, reply }: { id: number; reply: string }) =>
      call(
        api.POST("/v1/admin/parent-reports/{id}/handled", {
          params: { header: CSRF, path: { id } },
          body: { reply },
        }),
      ),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["parent-reports"] }),
  });
}

export function useParentCodes(q: string, officeId: number | undefined) {
  return useQuery({
    queryKey: ["parent-codes", q, officeId],
    queryFn: () =>
      call(
        api.GET("/v1/admin/parent-codes", {
          params: { query: { q, office_id: officeId } },
        }),
      ),
    enabled: q.trim().length >= 2,
    retry: false, // a person is waiting on the answer
  });
}

export type ParentSettings = Schemas["ParentSettings"];

/** The parents' part of the app: the school's phone (spec 12.7). */
export function useParentSettings() {
  return useQuery({
    queryKey: ["parent-settings"],
    queryFn: () => call(api.GET("/v1/admin/parent-settings")),
  });
}

export function useSaveParentSettings() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: { school_phone: string }) =>
      call(
        api.PUT("/v1/admin/parent-settings", {
          params: { header: CSRF },
          body,
        }),
      ),
    onSuccess: (now) => qc.setQueryData(["parent-settings"], now),
  });
}

/** While somebody guesses codes: only phones and networks used before sign in, for some hours; 0: off. */
export function useParentsKnownOnly() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (hours: number) =>
      call(
        api.PUT("/v1/admin/parent-settings/known-only", {
          params: { header: CSRF },
          body: { hours },
        }),
      ),
    onSuccess: (now) => qc.setQueryData(["parent-settings"], now),
  });
}

export type PracticeReport = Schemas["AdminPracticeReport"];

/** Students' issue reports on questions (spec 9.6): open or resolved, newest first. */
export function usePracticeReports(status: "open" | "resolved") {
  return useQuery({
    queryKey: ["practice-reports", status],
    queryFn: async () =>
      (
        await call(
          api.GET("/v1/admin/practice/reports", {
            params: { query: { status } },
          }),
        )
      ).reports,
    refetchInterval: 60_000,
  });
}

export function useSetReportStatus() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, status }: { id: string; status: "open" | "resolved" }) =>
      call(
        api.PUT("/v1/admin/practice/reports/{id}", {
          params: { path: { id }, header: CSRF },
          body: { status },
        }),
      ),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["practice-reports"] }),
  });
}

export type MakoReport = Schemas["AdminTutorReport"];

/** Mako's answers students reported (spec 45.5): open or resolved, newest first. */
export function useMakoReports(status: "open" | "resolved") {
  return useInfiniteQuery({
    queryKey: ["mako-reports", status],
    initialPageParam: undefined as number | undefined,
    queryFn: ({ pageParam }) =>
      call(
        api.GET("/v1/admin/tutor/reports", {
          params: { query: { status, before: pageParam } },
        }),
      ),
    getNextPageParam: (page) =>
      page.more ? page.reports[page.reports.length - 1]?.id : undefined,
    refetchInterval: 60_000,
  });
}

export function useSetMakoReportStatus() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, status }: { id: number; status: "open" | "resolved" }) =>
      call(
        api.PUT("/v1/admin/tutor/reports/{id}", {
          params: { path: { id }, header: CSRF },
          body: { status },
        }),
      ),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["mako-reports"] }),
  });
}

// ---- Competitions (the practice right; spec 26) ----

export type Competition = Schemas["Competition"];
export type CompetitionInput = Schemas["CompetitionInput"];
export type CompetitionQuestion = Schemas["CompetitionQuestion"];
export type CompetitionBoard = Schemas["CompetitionBoard"];

export function useCompetitions() {
  return useQuery({
    queryKey: ["competitions"],
    queryFn: () => call(api.GET("/v1/admin/competitions")),
  });
}

export function useCompetition(id: string) {
  return useQuery({
    queryKey: ["competitions", id],
    enabled: id !== "",
    queryFn: () =>
      call(
        api.GET("/v1/admin/competitions/{id}", { params: { path: { id } } }),
      ),
    staleTime: Infinity, // an open editor must not be refreshed under the person's hands
    refetchOnWindowFocus: false,
  });
}

export function useCompetitionBoard(id: string, live: boolean) {
  return useQuery({
    queryKey: ["competitions", id, "board"],
    enabled: id !== "",
    refetchInterval: live ? 15_000 : false,
    queryFn: () =>
      call(
        api.GET("/v1/admin/competitions/{id}/board", {
          params: { path: { id } },
        }),
      ),
  });
}

/** Makes (no id) or changes a competition. */
export function useSaveCompetition(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: CompetitionInput) =>
      call(
        id
          ? api.PUT("/v1/admin/competitions/{id}", {
              params: { header: CSRF, path: { id } },
              body,
            })
          : api.POST("/v1/admin/competitions", {
              params: { header: CSRF },
              body,
            }),
      ),
    onSuccess: () => void qc.invalidateQueries({ queryKey: ["competitions"] }),
  });
}

export function usePublishCompetition(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (on: boolean) =>
      call(
        on
          ? api.PUT("/v1/admin/competitions/{id}/published", {
              params: { header: CSRF, path: { id } },
            })
          : api.DELETE("/v1/admin/competitions/{id}/published", {
              params: { header: CSRF, path: { id } },
            }),
      ),
    onSuccess: () => void qc.invalidateQueries({ queryKey: ["competitions"] }),
  });
}

export function useDeleteCompetition(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () =>
      call(
        api.DELETE("/v1/admin/competitions/{id}", {
          params: { header: CSRF, path: { id } },
        }),
      ),
    onSuccess: () => void qc.invalidateQueries({ queryKey: ["competitions"] }),
  });
}

export function useDrawCompetition() {
  return useMutation({
    mutationFn: (body: {
      subject: "math" | "english";
      skills: string[];
      easy: number;
      medium: number;
      hard: number;
    }) =>
      call(
        api.POST("/v1/admin/competitions/draw", {
          params: { header: CSRF },
          body,
        }),
      ),
  });
}

export function useReservable(f: {
  competition?: string;
  subject?: "math" | "english";
  q?: string;
}) {
  return useQuery({
    queryKey: ["competitions", "reservable", f],
    queryFn: () =>
      call(
        api.GET("/v1/admin/competitions/reservable", {
          params: { query: f },
        }),
      ),
    placeholderData: keepPreviousData,
  });
}

// The teachers' rating for admins (spec 29.6 on), term grades (30) and who
// uses the platform (31).

export type RatingSettings = Schemas["RatingSettings"];
export type RatingGroup = Schemas["AdminRatingGroup"];
export type RatingWeek = Schemas["AdminRatingWeek"];
export type RatingReport = Schemas["AdminRatingReport"];
export type RatingPenalty = RatingReport["penalties"][number];
export type TermGradeSheet = Schemas["TermGradeSheet"];

export function useRatingSettings() {
  return useQuery({
    queryKey: ["rating", "settings"],
    queryFn: () => call(api.GET("/v1/admin/rating/settings")),
  });
}

export function useSaveRatingSettings() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: RatingSettings) =>
      call(
        api.PUT("/v1/admin/rating/settings", {
          params: { header: CSRF },
          body,
        }),
      ),
    onSuccess: (saved) => {
      qc.setQueryData(["rating", "settings"], saved);
      void qc.invalidateQueries({ queryKey: ["rating"] });
    },
  });
}

export function useSaveWeeklyFrom() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (from: string | null) =>
      call(
        api.PUT("/v1/admin/rating/weekly", {
          params: { header: CSRF },
          body: { from },
        }),
      ),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["rating"] }),
  });
}

export function useRatingWeek(week: string, officeId: number | undefined) {
  return useQuery({
    queryKey: ["rating", "week", week, officeId],
    queryFn: () =>
      call(
        api.GET("/v1/admin/rating/weeks", {
          params: { query: { week, office_id: officeId } },
        }),
      ),
    placeholderData: keepPreviousData,
  });
}

/** Marks a week as off, for a branch or (null) the whole school, or takes the mark back. */
export function useWeekOff() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ week, officeId, off, reason }: { week: string; officeId: number | null; off: boolean; reason: string }) =>
      call(
        api.PUT("/v1/admin/rating/weeks/{week}/off", {
          params: { header: CSRF, path: { week } },
          body: { office_id: officeId, off, reason },
        }),
      ),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["rating"] }),
  });
}

export function useRatingGroups(officeId: number | undefined) {
  return useQuery({
    queryKey: ["rating", "groups", officeId],
    queryFn: () =>
      call(
        api.GET("/v1/admin/rating/groups", {
          params: { query: { office_id: officeId } },
        }),
      ),
    placeholderData: keepPreviousData,
  });
}

export function useSetRatingRequired() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ ids, required }: { ids: number[]; required: boolean }) =>
      Promise.all(
        ids.map((id) =>
          call(
            api.PUT("/v1/admin/rating/groups/{id}", {
              params: { header: CSRF, path: { id } },
              body: { required },
            }),
          ),
        ),
      ),
    onSettled: () => qc.invalidateQueries({ queryKey: ["rating", "groups"] }),
  });
}

export function useSetRatingException() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({
      id,
      date,
      action,
      reason,
    }: {
      id: number;
      date: string;
      action: "cancelled" | "added";
      reason: string;
    }) =>
      call(
        api.PUT("/v1/admin/rating/groups/{id}/exceptions/{date}", {
          params: { header: CSRF, path: { id, date } },
          body: { action, reason },
        }),
      ),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["rating", "groups"] }),
  });
}

export function useDeleteRatingException() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, date }: { id: number; date: string }) =>
      call(
        api.DELETE("/v1/admin/rating/groups/{id}/exceptions/{date}", {
          params: { header: CSRF, path: { id, date } },
        }),
      ),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["rating", "groups"] }),
  });
}

export function useRatingReport(month: string, officeId: number | undefined) {
  return useQuery({
    queryKey: ["rating", "report", month, officeId],
    queryFn: () =>
      call(
        api.GET("/v1/admin/rating/report", {
          params: { query: { month, office_id: officeId } },
        }),
      ),
    placeholderData: keepPreviousData,
  });
}

export function useReviewPenalty() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({
      id,
      status,
      note,
    }: {
      id: number;
      status: "open" | "waived";
      note: string;
    }) =>
      call(
        api.POST("/v1/admin/rating/penalties/{id}/review", {
          params: { header: CSRF, path: { id } },
          body: { status, note },
        }),
      ),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["rating"] }),
  });
}

export function useSettleRatings() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () =>
      call(api.POST("/v1/admin/rating/settle", { params: { header: CSRF } })),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["rating"] }),
  });
}

export function useRatingHidden(q: string) {
  return useQuery({
    queryKey: ["rating", "hidden", q],
    queryFn: () =>
      call(
        api.GET("/v1/admin/rating/hidden", {
          params: { query: q ? { q } : {} },
        }),
      ),
    placeholderData: keepPreviousData,
  });
}

export function useSetRatingHidden() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ clientId, hidden }: { clientId: number; hidden: boolean }) =>
      call(
        api.PUT("/v1/admin/rating/hidden/{client_id}", {
          params: { header: CSRF, path: { client_id: clientId } },
          body: { hidden },
        }),
      ),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["rating", "hidden"] }),
  });
}

export function useTermGrades(
  groupId: number | undefined,
  year: string,
  term: "midterm" | "final",
) {
  return useQuery({
    queryKey: ["term-grades", groupId, year, term],
    enabled: groupId !== undefined,
    queryFn: () =>
      call(
        api.GET("/v1/admin/term-grades", {
          params: { query: { group_id: groupId!, year, term } },
        }),
      ),
  });
}

export function useSaveTermGrades() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: {
      group_id: number;
      academic_year: string;
      term: "midterm" | "final";
      maximum: number;
      awarded_on: string;
      grades: { client_id: number; score: number | null }[];
    }) =>
      call(
        api.PUT("/v1/admin/term-grades", { params: { header: CSRF }, body }),
      ),
    onSuccess: (sheet, body) =>
      qc.setQueryData(
        ["term-grades", body.group_id, body.academic_year, body.term],
        sheet,
      ),
  });
}

export function useActivityReport() {
  return useQuery({
    queryKey: ["activity"],
    queryFn: () => call(api.GET("/v1/admin/reports/activity")),
    refetchInterval: 60_000,
  });
}

// ---- The Arena's moderation (spec 33) ----

export type ArenaReport = Schemas["AdminArenaReport"];
export type ArenaRemoved = Schemas["AdminArenaMessage"];

export function useArenaModeration(enabled = true) {
  return useQuery({
    enabled,
    queryKey: ["arena-moderation"],
    queryFn: () => call(api.GET("/v1/admin/arena/moderation")),
    refetchInterval: 60_000,
  });
}

export function useArenaReports(status: "open" | "closed") {
  return useQuery({
    queryKey: ["arena-reports", status],
    queryFn: async () =>
      (
        await call(
          api.GET("/v1/admin/arena/reports", {
            params: { query: { status } },
          }),
        )
      ).reports,
    refetchInterval: 60_000,
  });
}

export function useArenaRemoved() {
  return useQuery({
    queryKey: ["arena-removed"],
    queryFn: async () =>
      (await call(api.GET("/v1/admin/arena/removed"))).messages,
    refetchInterval: 60_000,
  });
}

export function useArenaMutes() {
  return useQuery({
    queryKey: ["arena-mutes"],
    queryFn: async () => (await call(api.GET("/v1/admin/arena/mutes"))).mutes,
    refetchInterval: 60_000,
  });
}

/** After any change, everything on the page is read again. */
function useArenaRefresh() {
  const qc = useQueryClient();
  return () =>
    Promise.all(
      ["arena-moderation", "arena-reports", "arena-removed", "arena-mutes"].map(
        (k) => qc.invalidateQueries({ queryKey: [k] }),
      ),
    );
}

export function useCloseArenaReport() {
  const refresh = useArenaRefresh();
  return useMutation({
    mutationFn: ({ id, undo }: { id: number; undo: boolean }) =>
      call(
        api.POST("/v1/admin/arena/reports/{id}/close", {
          params: { path: { id }, header: CSRF },
          body: { undo },
        }),
      ),
    onSuccess: refresh,
  });
}

export function useArenaMessage() {
  const refresh = useArenaRefresh();
  return useMutation({
    mutationFn: ({ id, action }: { id: number; action: "remove" | "restore" }) =>
      action === "remove"
        ? call(
            api.POST("/v1/admin/arena/messages/{id}/remove", {
              params: { path: { id }, header: CSRF },
              body: {},
            }),
          )
        : call(
            api.POST("/v1/admin/arena/messages/{id}/restore", {
              params: { path: { id }, header: CSRF },
            }),
          ),
    onSuccess: refresh,
  });
}

export function useUnmute() {
  const refresh = useArenaRefresh();
  return useMutation({
    mutationFn: (player: number) =>
      call(
        api.DELETE("/v1/admin/arena/mutes/{id}", {
          params: { path: { id: player }, header: CSRF },
        }),
      ),
    onSuccess: refresh,
  });
}

export type WaitingText = Schemas["AdminWaitingText"];

/** Texts of those who don't let the AI read them, waiting for a person (spec 45.2). */
export function useWaitingTexts() {
  return useQuery({
    queryKey: ["waiting-texts"],
    queryFn: async () => (await call(api.GET("/v1/admin/waiting-texts"))).texts,
    refetchInterval: 60_000,
  });
}

export function useDecideText() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({
      id,
      accept,
      text,
    }: {
      id: number;
      accept: boolean;
      text: string;
    }) =>
      call(
        api.POST("/v1/admin/waiting-texts/{id}/decide", {
          params: { path: { id }, header: CSRF },
          body: { accept, text },
        }),
      ),
    // Also after a refusal: it was decided or changed meanwhile.
    onSettled: () =>
      Promise.all(
        ["waiting-texts", "arena-moderation"].map((k) =>
          qc.invalidateQueries({ queryKey: [k] }),
        ),
      ),
  });
}

// ---- Mid-term and final exams (spec 35) ----

export type Exam = Schemas["Exam"];
export type ExamInput = Schemas["ExamInput"];
export type ExamSession = Schemas["ExamSession"];
export type ExamSessionDetail = Schemas["ExamSessionDetail"];
export type ExamSessionInput = Schemas["ExamSessionInput"];
export type ExamOptions = Schemas["ExamOptions"];
export type ExamSeat = Schemas["ExamSeat"];
export type ExamPaper = Schemas["ExamPaper"];
export type ExamKeyItem = Schemas["ExamKeyItem"];
export type ExamChange = Schemas["ExamChange"];
export type ExamAppeal = Schemas["ExamAppeal"];
export type ExamSeatStatus = Schemas["ExamSeatStatus"];
/** One paper as the answer sheet sends it. */
export type PaperInput = { id: number; answers: Record<string, string>; status: ExamSeatStatus; reason: string };

export function useExams() {
  return useQuery({
    queryKey: ["exams"],
    queryFn: () => call(api.GET("/v1/admin/exams")),
  });
}

export function useExam(id: string) {
  return useQuery({
    queryKey: ["exams", id],
    enabled: id !== "",
    queryFn: () =>
      call(api.GET("/v1/admin/exams/{id}", { params: { path: { id } } })),
  });
}

export function useExamOptions() {
  return useQuery({
    queryKey: ["exams", "options"],
    queryFn: () => call(api.GET("/v1/admin/exams/options")),
    staleTime: 60_000,
  });
}

/** Makes (no id) or changes an exam. */
export function useSaveExam(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: ExamInput) =>
      call(
        id
          ? api.PUT("/v1/admin/exams/{id}", {
              params: { header: CSRF, path: { id } },
              body,
            })
          : api.POST("/v1/admin/exams", { params: { header: CSRF }, body }),
      ),
    onSuccess: () => void qc.invalidateQueries({ queryKey: ["exams"] }),
  });
}

export function useDeleteExam(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () =>
      call(
        api.DELETE("/v1/admin/exams/{id}", {
          params: { header: CSRF, path: { id } },
        }),
      ),
    onSuccess: () => void qc.invalidateQueries({ queryKey: ["exams"] }),
  });
}

export function useAddExamSession(examId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: ExamSessionInput) =>
      call(
        api.POST("/v1/admin/exams/{id}/sessions", {
          params: { header: CSRF, path: { id: examId } },
          body,
        }),
      ),
    onSuccess: () => void qc.invalidateQueries({ queryKey: ["exams"] }),
  });
}

export function useExamSession(id: string) {
  return useQuery({
    queryKey: ["exam-sessions", id],
    enabled: id !== "",
    queryFn: () =>
      call(
        api.GET("/v1/admin/exam-sessions/{id}", { params: { path: { id } } }),
      ),
  });
}

/** The sitting as the API answered a change: written into its query, and the exams and re-checks refetched. */
function useSessionChange<T>(
  id: string,
  fn: (v: T) => Promise<ExamSessionDetail>,
) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: fn,
    onSuccess: (s) => {
      qc.setQueryData(["exam-sessions", id], s);
      void qc.invalidateQueries({ queryKey: ["exams"] });
      void qc.invalidateQueries({ queryKey: ["exam-appeals"] });
    },
  });
}

/** Saves typed papers (spec 35.3): their answers and status. */
export function useSavePapers(id: string) {
  return useSessionChange(id, (seats: PaperInput[]) =>
    call(
      api.PUT("/v1/admin/exam-sessions/{id}/papers", {
        params: { header: CSRF, path: { id } },
        body: { seats },
      }),
    ),
  );
}

/** Marks the sitting's typed, pending papers checked. */
export function useCheckTyped(id: string) {
  return useSessionChange(id, () =>
    call(
      api.POST("/v1/admin/exam-sessions/{id}/checked", {
        params: { header: CSRF, path: { id } },
      }),
    ),
  );
}

/** Corrects a published paper, with a reason; answers its open re-check. */
export function useCorrectPaper(sessionId: string) {
  return useSessionChange(
    sessionId,
    (v: { seat: number; answers: Record<string, string>; status: Exclude<ExamSeatStatus, "pending">; reason: string }) =>
      call(
        api.POST("/v1/admin/exam-seats/{id}/correction", {
          params: { header: CSRF, path: { id: v.seat } },
          body: { answers: v.answers, status: v.status, reason: v.reason },
        }),
      ),
  );
}

/** The re-checks students asked for, open first (spec 35.6). */
export function useExamAppeals() {
  return useQuery({
    queryKey: ["exam-appeals"],
    queryFn: () => call(api.GET("/v1/admin/exam-appeals")),
  });
}

/** Answers a re-check, keeping the result. */
export function useKeepResult() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (v: { id: number; response: string }) =>
      call(
        api.POST("/v1/admin/exam-appeals/{id}/keep", {
          params: { header: CSRF, path: { id: v.id } },
          body: { response: v.response },
        }),
      ),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["exam-appeals"] });
      void qc.invalidateQueries({ queryKey: ["exam-sessions"] });
      void qc.invalidateQueries({ queryKey: ["exams"] });
    },
  });
}

export function useUpdateExamSession(id: string) {
  return useSessionChange(id, (body: ExamSessionInput) =>
    call(
      api.PUT("/v1/admin/exam-sessions/{id}", {
        params: { header: CSRF, path: { id } },
        body,
      }),
    ),
  );
}

export function useAddExamSeats(id: string) {
  return useSessionChange(id, (student_ids: number[]) =>
    call(
      api.POST("/v1/admin/exam-sessions/{id}/seats", {
        params: { header: CSRF, path: { id } },
        body: { student_ids },
      }),
    ),
  );
}

/** Publishes now (null) or at a time; cancel takes a schedule back. */
export function usePublishExamSession(id: string) {
  return useSessionChange(id, (at: string | null | "cancel") =>
    call(
      at === "cancel"
        ? api.DELETE("/v1/admin/exam-sessions/{id}/publication", {
            params: { header: CSRF, path: { id } },
          })
        : api.PUT("/v1/admin/exam-sessions/{id}/publication", {
            params: { header: CSRF, path: { id } },
            body: { at },
          }),
    ),
  );
}

export function useDeleteExamSession(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () =>
      call(
        api.DELETE("/v1/admin/exam-sessions/{id}", {
          params: { header: CSRF, path: { id } },
        }),
      ),
    onSuccess: () => void qc.invalidateQueries({ queryKey: ["exams"] }),
  });
}

// ---- The examiners' test library (spec 40.5) ----

export type ExamTestSummary = Schemas["ExamTestSummary"];
export type ExamTest = Schemas["ExamTest"];
export type ExamTestQuestion = Schemas["ExamTestQuestion"];
export type ExamTestFigure = Schemas["ExamTestFigure"];
export type ExamTestModule = Schemas["ExamTestModule"];
export type ExamTestJob = Schemas["ExamTestJob"];
export type ExamTestMetaInput = Schemas["ExamTestMetaInput"];
export type ExamTestQuestionInput = Schemas["ExamTestQuestionInput"];
export type ExamTestFileKind = "original" | "booklet" | "key";

/** Where one of a test's PDFs is read (download=1 for an attachment). */
export function examTestFile(id: string, kind: ExamTestFileKind, download = false): string {
  return `/v1/admin/exam-tests/${id}/files/${kind}${download ? "?download=1" : ""}`;
}

/** Where a question's figure is read: as shown, or its cut or redraw. */
export function examTestFigure(id: string, n: number, name: string, v?: "cut" | "redrawn"): string {
  return `/v1/admin/exam-tests/${id}/questions/${n}/figures/${encodeURIComponent(name)}${v ? `?v=${v}` : ""}`;
}

/** The PDFs are being made again after a change (the worker waits 20 s for the edits to stop). */
export const rebuilding = (t: ExamTestSummary) => t.files.stale && !t.files.build_error && t.state !== "importing" && t.state !== "failed";

export function useExamTests() {
  return useQuery({
    queryKey: ["exam-tests"],
    queryFn: () => call(api.GET("/v1/admin/exam-tests")),
    // Claude's imports report their steps as they go.
    refetchInterval: (q) => (q.state.data?.tests.some((t) => t.job?.open || rebuilding(t)) ? 3000 : false),
  });
}

export function useExamTest(id: string) {
  return useQuery({
    queryKey: ["exam-tests", id],
    enabled: id !== "",
    queryFn: () => call(api.GET("/v1/admin/exam-tests/{id}", { params: { path: { id } } })),
    refetchInterval: (q) => {
      const t = q.state.data;
      return t && (t.job?.open || rebuilding(t)) ? 3000 : false;
    },
  });
}

/** Sends a file as the body, the way the library's uploads take one. */
async function sendFile<T>(url: string, method: "POST" | "PUT", file: Blob, type: string): Promise<T> {
  let res: Response;
  try {
    res = await fetch(url, { method, body: file, credentials: "same-origin", headers: { "Content-Type": type, ...CSRF } });
  } catch {
    throw new ApiError(0, "network", "Can’t reach SATMAKON. Check the connection and try again.");
  }
  if (res.ok) return (await res.json()) as T;
  const json = (await res.json().catch(() => ({}))) as { error?: { code?: string; message?: string; request_id?: string } };
  if (res.status === 413 && !json.error) throw new ApiError(413, "too_large", "The file is too large.");
  throw new ApiError(res.status, json.error?.code ?? "unknown", json.error?.message ?? `Unexpected answer (${res.status}).`, json.error?.request_id);
}

/** A test as the API answered a change: written into its query; the list and the sitting form's choices refetched. */
function useTestChange<T>(fn: (v: T) => Promise<ExamTest>) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: fn,
    onSuccess: (t) => {
      qc.setQueryData(["exam-tests", t.id], t);
      void qc.invalidateQueries({ queryKey: ["exam-tests"], exact: true });
      void qc.invalidateQueries({ queryKey: ["exams", "options"] });
    },
  });
}

export type ImportInput = { file: File; subject: "english" | "math"; title: string; level: string; kinds: string[] };

export function useImportExamTest() {
  return useTestChange(({ file, subject, title, level, kinds }: ImportInput) => {
    const q = new URLSearchParams({ subject, name: file.name });
    if (title.trim()) q.set("title", title.trim());
    if (level.trim()) q.set("level", level.trim());
    if (kinds.length) q.set("kinds", kinds.join(","));
    return sendFile<ExamTest>(`/v1/admin/exam-tests?${q}`, "POST", file, "application/pdf");
  });
}

export function useSaveExamTest(id: string) {
  return useTestChange((body: ExamTestMetaInput) =>
    call(api.PUT("/v1/admin/exam-tests/{id}", { params: { header: CSRF, path: { id } }, body })),
  );
}

/** Retry an import, make the PDFs, approve, or reopen. */
export function useExamTestAction(id: string) {
  return useTestChange((action: "retry" | "build" | "approve" | "reopen") => {
    const params = { params: { header: CSRF, path: { id } } };
    switch (action) {
      case "retry":
        return call(api.POST("/v1/admin/exam-tests/{id}/retry", params));
      case "build":
        return call(api.POST("/v1/admin/exam-tests/{id}/build", params));
      case "approve":
        return call(api.POST("/v1/admin/exam-tests/{id}/approve", params));
      case "reopen":
        return call(api.POST("/v1/admin/exam-tests/{id}/reopen", params));
    }
  });
}

export function useDeleteExamTest(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => call(api.DELETE("/v1/admin/exam-tests/{id}", { params: { header: CSRF, path: { id } } })),
    onSuccess: () => {
      qc.removeQueries({ queryKey: ["exam-tests", id] });
      void qc.invalidateQueries({ queryKey: ["exam-tests"], exact: true });
      void qc.invalidateQueries({ queryKey: ["exams", "options"] });
    },
  });
}

export function useSaveExamTestQuestion(id: string) {
  return useTestChange(({ n, body }: { n: number; body: ExamTestQuestionInput }) =>
    call(api.PUT("/v1/admin/exam-tests/{id}/questions/{n}", { params: { header: CSRF, path: { id, n } }, body })),
  );
}

/** A new question at `number` (0: last). */
export function useAddExamTestQuestion(id: string) {
  return useTestChange((body: ExamTestQuestionInput & { number?: number }) =>
    call(api.POST("/v1/admin/exam-tests/{id}/questions", { params: { header: CSRF, path: { id } }, body })),
  );
}

export function useDeleteExamTestQuestion(id: string) {
  return useTestChange((n: number) =>
    call(api.DELETE("/v1/admin/exam-tests/{id}/questions/{n}", { params: { header: CSRF, path: { id, n } } })),
  );
}

export function useCheckExamTestQuestion(id: string) {
  return useTestChange(({ n, checked }: { n: number; checked: boolean }) =>
    call(api.PUT("/v1/admin/exam-tests/{id}/questions/{n}/checked", { params: { header: CSRF, path: { id, n } }, body: { checked } })),
  );
}

/** An examiner's own picture in place of a figure (PNG, JPEG or SVG). */
export function useReplaceExamTestFigure(id: string) {
  return useTestChange(({ n, name, file }: { n: number; name: string; file: File }) =>
    sendFile<ExamTest>(examTestFigure(id, n, name), "PUT", file, file.type || "application/octet-stream"),
  );
}

// ---- Support lessons (spec 36) ----

export type SupportTeacher = Schemas["AdminSupportTeacher"];
export type SupportTeacherDetail = Schemas["AdminSupportTeacherDetail"];
export type SupportTeacherInput = Schemas["SupportTeacherInput"];
export type SupportWindow = Schemas["SupportWindow"];
export type SupportSession = Schemas["SupportSession"];
export type SupportTopic = Schemas["AdminSupportTopic"];
export type SupportTopicInput = Schemas["SupportTopicInput"];
export type SupportLessons = { sessions: Schemas["AdminSupportSession"][]; waiting: Schemas["AdminSupportWaiting"][] };

export function useSupportTeachers() {
  return useQuery({
    queryKey: ["support", "teachers"],
    queryFn: () => call(api.GET("/v1/admin/support/teachers")),
  });
}

/** HolliHop's teachers who could become support teachers, by name. */
export function useSupportCandidates(q: string) {
  return useQuery({
    queryKey: ["support", "candidates", q],
    queryFn: () => call(api.GET("/v1/admin/support/candidates", { params: { query: { q } } })),
    placeholderData: keepPreviousData,
  });
}

export function useSupportTeacher(id: number) {
  return useQuery({
    queryKey: ["support", "teacher", id],
    enabled: id !== 0, // below zero: an account made here
    queryFn: () => call(api.GET("/v1/admin/support/teachers/{id}", { params: { path: { id } } })),
  });
}

/** A support teacher as the API answered a change: written into its query, the lists refetched. */
function useSupportTeacherChange<T>(fn: (v: T) => Promise<SupportTeacherDetail>) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: fn,
    onSuccess: (d) => {
      qc.setQueryData(["support", "teacher", d.profile.id], d);
      void qc.invalidateQueries({ queryKey: ["support", "teachers"] });
      void qc.invalidateQueries({ queryKey: ["support", "candidates"] });
      void qc.invalidateQueries({ queryKey: ["support", "lessons"] });
    },
  });
}

export function useAddSupportTeacher() {
  return useSupportTeacherChange((body: SupportTeacherInput) => call(api.POST("/v1/admin/support/teachers", { params: { header: CSRF }, body })));
}

export function useChangeSupportTeacher(id: number) {
  return useSupportTeacherChange((body: SupportTeacherInput) =>
    call(api.PUT("/v1/admin/support/teachers/{id}", { params: { header: CSRF, path: { id } }, body })),
  );
}

export type SupportAccountInput = Schemas["SupportAccountInput"];
export type SupportSamePhone = Schemas["SupportSamePhone"];

/** The account of a support teacher HolliHop has no card for (spec 36.6). */
export function useAddSupportAccount() {
  return useSupportTeacherChange((body: Schemas["SupportAccountNew"]) => call(api.POST("/v1/admin/support/accounts", { params: { header: CSRF }, body })));
}

export function useChangeSupportAccount(id: number) {
  return useSupportTeacherChange((body: SupportAccountInput) =>
    call(api.PUT("/v1/admin/support/teachers/{id}/account", { params: { header: CSRF, path: { id } }, body })),
  );
}

/** Switches a support teacher off or on again. */
export function useSwitchSupport(id: number) {
  const qc = useQueryClient();
  const m = useSupportTeacherChange((v: { on: true } | { on: false; confirm: boolean; reason: string }) =>
    v.on
      ? call(api.POST("/v1/admin/support/teachers/{id}/on", { params: { header: CSRF, path: { id } } }))
      : call(api.POST("/v1/admin/support/teachers/{id}/off", { params: { header: CSRF, path: { id } }, body: { confirm: v.confirm, reason: v.reason } })),
  );
  return { ...m, refresh: () => void qc.invalidateQueries({ queryKey: ["support", "attached", id] }) };
}

/** Accounts made here whose number a HolliHop person has too. */
export function useSamePhone() {
  return useQuery({ queryKey: ["support", "same-phone"], queryFn: () => call(api.GET("/v1/admin/support/same-phone")) });
}

/** One person: join them; two: leave them apart. */
export function useSettleSamePhone() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async ({ id, join }: { id: number; join: boolean }): Promise<number | null> => {
      const params = { header: CSRF, path: { id } };
      if (join) return (await call(api.POST("/v1/admin/support/same-phone/{id}/join", { params }))).teacher_id;
      await call(api.POST("/v1/admin/support/same-phone/{id}/leave", { params }));
      return null;
    },
    onSuccess: () => void qc.invalidateQueries({ queryKey: ["support"] }),
  });
}

export function useSupportHours(id: number) {
  return useSupportTeacherChange((hours: SupportWindow[]) =>
    call(api.PUT("/v1/admin/support/teachers/{id}/hours", { params: { header: CSRF, path: { id } }, body: { hours } })),
  );
}

/** Sets a support teacher's public photo (the picture is sent as it is: a JPEG the page made); null takes it away. */
export function useSupportPortrait(id: number) {
  const qc = useQueryClient();
  const change = useSupportTeacherChange((image: Blob | null) => {
    const params = { header: CSRF, path: { id } };
    return call(
      image
        ? api.PUT("/v1/admin/support/teachers/{id}/portrait", {
            params,
            body: image as unknown as string,
            bodySerializer: (b: unknown) => b as BodyInit,
            headers: { "Content-Type": image.type || "image/jpeg" },
          })
        : api.DELETE("/v1/admin/support/teachers/{id}/portrait", { params }),
    );
  });
  return {
    ...change,
    // The portraits' own page shows it too.
    save: (image: Blob | null) => change.mutateAsync(image).then(() => qc.invalidateQueries({ queryKey: ["sat", "portraits"] })),
  };
}

export function useRemoveSupportTeacher(id: number) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => call(api.DELETE("/v1/admin/support/teachers/{id}", { params: { header: CSRF, path: { id } } })),
    onSuccess: () => {
      qc.removeQueries({ queryKey: ["support", "teacher", id] });
      void qc.invalidateQueries({ queryKey: ["support"] });
    },
  });
}

export function useSupportTopics() {
  return useQuery({
    queryKey: ["support", "topics"],
    queryFn: () => call(api.GET("/v1/admin/support/topics")),
  });
}

/** Adds a topic (id 0) or changes one. */
export function useSaveSupportTopic() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, body }: { id: number; body: SupportTopicInput }) =>
      call(
        id === 0
          ? api.POST("/v1/admin/support/topics", { params: { header: CSRF }, body })
          : api.PUT("/v1/admin/support/topics/{id}", { params: { header: CSRF, path: { id } }, body }),
      ),
    onSuccess: (d) => qc.setQueryData(["support", "topics"], d),
  });
}

export function useSupportLessons(from: string, to: string, teacher: number) {
  return useQuery({
    queryKey: ["support", "lessons", from, to, teacher],
    queryFn: () =>
      call(api.GET("/v1/admin/support/lessons", { params: { query: { from, to, ...(teacher !== 0 ? { teacher } : {}) } } })) as Promise<SupportLessons>,
    placeholderData: keepPreviousData,
  });
}

export function useCancelSupportSession() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, reason }: { id: string; reason: string }) =>
      call(api.POST("/v1/admin/support/sessions/{id}/cancel", { params: { header: CSRF, path: { id } }, body: { reason } })),
    onSuccess: () => void qc.invalidateQueries({ queryKey: ["support"] }),
  });
}

// ---- SAT results (spec 37) ----

export type SatOverview = Schemas["SatOverview"];
export type SatTeacherRow = Schemas["SatTeacherRow"];
export type SatTeacherDetail = Schemas["SatTeacherDetail"];
export type SatSitting = Schemas["SatSitting"];
export type SatBucket = Schemas["SatBucket"];
export type SatResult = Schemas["SatResult"];
export type SatResultDetail = Schemas["SatResultDetail"];
export type SatImprovement = Schemas["SatImprovement"];
export type SatCandidate = Schemas["SatCandidate"];
export type SatSettings = Schemas["SatSettings"];
export type SatThresholds = Schemas["SatThresholds"];
export type SatPointsTable = Schemas["SatPointsTable"];
export type SatPointRow = Schemas["SatPointRow"];
export type SatBonusTable = Schemas["SatBonusTable"];
export type SatBonusRow = Schemas["SatBonusRow"];
export type SatBonuses = Schemas["SatBonuses"];
export type SatBonusTeacher = Schemas["SatBonusTeacher"];
export type SatBonusItem = Schemas["SatBonusItem"];
export type SatCreditShare = Schemas["SatCreditShare"];
export type SatSenderChange = Schemas["SatSenderChange"];
export type SatRematch = Schemas["SatRematch"];
export type SatStatus = SatResult["status"];
export type SatSubject = Schemas["SatCredit"]["subject"];

/** HolliHop is still being read (a minute or two after the API starts): the API asks to be asked again. */
export function readingHolliHop(error: unknown): boolean {
  return error instanceof ApiError && error.code === "hollihop_loading";
}

/** A query that names HolliHop's people asks again while HolliHop is read (each try waits up to 20 s there). */
const untilRead = {
  retry: (count: number, error: Error) =>
    readingHolliHop(error) ? count < 40 : !(error instanceof ApiError && error.status > 0 && error.status < 500) && count < 2,
  retryDelay: (count: number, error: Error) => (readingHolliHop(error) ? 3000 : Math.min(1000 * 2 ** count, 30000)),
};

/** A change asks again only while HolliHop is read; it is safe to send twice. */
const changeUntilRead = {
  retry: (count: number, error: Error) => readingHolliHop(error) && count < 40,
  retryDelay: 3000,
};

/** The statistics' period and place: empty strings and zeros mean all. */
export type SatPeriod = { from: string; to: string; place: Place };

const periodQuery = (p: SatPeriod) => ({
  ...(p.from ? { from: p.from } : {}),
  ...(p.to ? { to: p.to } : {}),
  ...placeQuery(p.place),
});

export function useSatStats(p: SatPeriod) {
  return useQuery({
    queryKey: ["sat", "stats", p],
    queryFn: () => call(api.GET("/v1/admin/sat/stats", { params: { query: periodQuery(p) } })),
    placeholderData: keepPreviousData,
  });
}

export function useSatTeacher(id: number, p: SatPeriod) {
  return useQuery({
    queryKey: ["sat", "teacher", id, p],
    queryFn: () => call(api.GET("/v1/admin/sat/teachers/{id}", { params: { path: { id }, query: periodQuery(p) } })),
    placeholderData: keepPreviousData,
  });
}

/** The teachers' bonuses for one SAT date (spec 37.11): the newest when
 * `date` is empty. */
export function useSatBonuses(date: string, place: Place) {
  return useQuery({
    queryKey: ["sat", "bonuses", date, place],
    queryFn: () =>
      call(api.GET("/v1/admin/sat/bonuses", { params: { query: { ...(date ? { date } : {}), ...placeQuery(place) } } })),
    placeholderData: keepPreviousData,
    ...untilRead,
  });
}

/** The certificates list's filter (spec 37.8): a status ("" for all) or
 * the self-studies, a teacher (0: everyone) and a search. */
export type SatListFilter = { status: SatStatus | ""; view: "" | "self_study"; teacher: number; q: string; page: number };

export function useSatResults(f: SatListFilter) {
  return useQuery({
    queryKey: ["sat", "results", f],
    queryFn: () =>
      call(
        api.GET("/v1/admin/sat/results", {
          params: {
            query: {
              ...(f.view ? { view: f.view } : f.status ? { status: f.status } : {}),
              ...(f.teacher ? { teacher: f.teacher } : {}),
              ...(f.q ? { q: f.q } : {}),
              page: f.page,
            },
          },
        }),
      ),
    placeholderData: keepPreviousData,
  });
}

/** The students with more than one certificate (spec 37.8's improvements). */
export function useSatImprovements(teacher: number, q: string, page: number) {
  return useQuery({
    queryKey: ["sat", "improvements", teacher, q, page],
    queryFn: () =>
      call(
        api.GET("/v1/admin/sat/improvements", {
          params: { query: { ...(teacher ? { teacher } : {}), ...(q ? { q } : {}), page } },
        }),
      ),
    placeholderData: keepPreviousData,
  });
}

export function useSatResult(id: number) {
  return useQuery({
    queryKey: ["sat", "result", id],
    queryFn: () => call(api.GET("/v1/admin/sat/results/{id}", { params: { path: { id } } })),
    ...untilRead,
  });
}

/** A result as the API answered a change: written into its query, the lists and figures refetched. */
function useSatResultChange<V>(fn: (v: V) => Promise<SatResultDetail>) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: fn,
    onSuccess: (d) => {
      qc.setQueryData(["sat", "result", d.id], d);
      void qc.invalidateQueries({ predicate: (q) => q.queryKey[0] === "sat" && q.queryKey[1] !== "result" });
    },
    ...changeUntilRead,
  });
}

export function useSatSetStudent() {
  return useSatResultChange(({ id, student }: { id: number; student: number }) =>
    call(api.PUT("/v1/admin/sat/results/{id}/student", { params: { header: CSRF, path: { id } }, body: { student_id: student } })),
  );
}

/** A subject's credit: a teacher, a place (an office id), both, or neither to take it away. */
/** One teacher's share of a subject split by hand (spec 37.8). */
export type SatShareIn = { teacher_id: number; office_id: number | null; points: number };

/** A subject's credit by hand: a teacher, a place, both or neither, or
 * `shares` to split its points between teachers, with `bonusTeacher` the
 * share's teacher who gets the bonus (0: as the lessons say). */
export function useSatSetCredit() {
  return useSatResultChange(
    ({
      id,
      subject,
      teacher,
      office,
      shares,
      bonusTeacher,
    }: {
      id: number;
      subject: SatSubject;
      teacher: number | null;
      office: number | null;
      shares?: SatShareIn[];
      bonusTeacher?: number;
    }) =>
      call(
        api.PUT("/v1/admin/sat/results/{id}/credits/{subject}", {
          params: { header: CSRF, path: { id, subject } },
          body: shares ? { shares, bonus_teacher_id: bonusTeacher ?? 0 } : { teacher_id: teacher, office_id: office },
        }),
      ),
  );
}

export function useSatSetStatus() {
  return useSatResultChange(({ id, status, note }: { id: number; status: SatStatus; note: string }) =>
    call(api.PUT("/v1/admin/sat/results/{id}/status", { params: { header: CSRF, path: { id } }, body: { status, note } })),
  );
}

/** HolliHop's students by name, with whether each studied before the sitting. */
export function useSatFindStudents(q: string, date: string) {
  return useQuery({
    queryKey: ["sat", "students", q, date],
    queryFn: () => call(api.GET("/v1/admin/sat/students", { params: { query: { q, date } } })),
    enabled: q.length >= 2,
    placeholderData: keepPreviousData,
    ...untilRead,
  });
}

/** HolliHop's teachers by name. */
export function useSatFindTeachers(q: string) {
  return useQuery({
    queryKey: ["sat", "teachers", q],
    queryFn: () => call(api.GET("/v1/admin/sat/teachers", { params: { query: { q } } })),
    enabled: q.length >= 2,
    placeholderData: keepPreviousData,
    ...untilRead,
  });
}

export function useSatSettings() {
  return useQuery({
    queryKey: ["sat", "settings"],
    queryFn: () => call(api.GET("/v1/admin/sat/settings")),
    ...untilRead,
  });
}

/** Settings as the API answered a change: the figures follow them. */
function useSatSettingsChange<V, R extends SatSettings = SatSettings>(fn: (v: V) => Promise<R>) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: fn,
    onSuccess: (d) => {
      qc.setQueryData(["sat", "settings"], d);
      void qc.invalidateQueries({ predicate: (q) => q.queryKey[0] === "sat" && q.queryKey[1] !== "settings" });
    },
    ...changeUntilRead,
  });
}

export function useSatSavePoints() {
  return useSatSettingsChange((body: SatPointsTable) => call(api.PUT("/v1/admin/sat/settings/points", { params: { header: CSRF }, body })));
}

export function useSatSaveBonuses() {
  return useSatSettingsChange((body: SatBonusTable) => call(api.PUT("/v1/admin/sat/settings/bonuses", { params: { header: CSRF }, body })));
}

export function useSatMerge() {
  return useSatSettingsChange(({ id, into }: { id: number; into: number | null }) =>
    call(
      into === null
        ? api.DELETE("/v1/admin/sat/merges/{id}", { params: { header: CSRF, path: { id } } })
        : api.PUT("/v1/admin/sat/merges/{id}", { params: { header: CSRF, path: { id } }, body: { into_id: into } }),
    ),
  );
}

export function useSatSetSender() {
  return useSatSettingsChange(({ id, teacher, learn }: { id: number; teacher: number | null; learn: boolean }) =>
    call(api.PUT("/v1/admin/sat/senders/{id}", { params: { header: CSRF, path: { id } }, body: { teacher_id: teacher, learn } })),
  );
}

export type SatPortrait = Schemas["SatPortrait"];

/** The teachers' portraits (spec 37.10), with the results_settings right. */
export function useSatPortraits() {
  return useQuery({
    queryKey: ["sat", "portraits"],
    queryFn: () => call(api.GET("/v1/admin/sat/portraits")),
  });
}

function useSatPortraitChange<V>(fn: (v: V) => Promise<{ teachers: SatPortrait[] }>) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: fn,
    onSuccess: (d) => {
      qc.setQueryData(["sat", "portraits"], d);
      void qc.invalidateQueries({ predicate: (q) => q.queryKey[0] === "sat" && q.queryKey[1] !== "portraits" });
    },
  });
}

/** Sets a teacher's portrait: the picture is sent as it is (a JPEG the page made). */
export function useSatSetPortrait() {
  return useSatPortraitChange(({ id, image }: { id: number; image: Blob }) =>
    call(
      api.PUT("/v1/admin/sat/portraits/{id}", {
        params: { header: CSRF, path: { id } },
        body: image as unknown as string,
        bodySerializer: (b: unknown) => b as BodyInit,
        headers: { "Content-Type": image.type || "image/jpeg" },
      }),
    ),
  );
}

export function useSatRemovePortrait() {
  return useSatPortraitChange((id: number) => call(api.DELETE("/v1/admin/sat/portraits/{id}", { params: { header: CSRF, path: { id } } })));
}

/** Whether a Match again is under way on the server. */
export function rematchRunning(run: SatRematch | undefined): boolean {
  return run?.state === "reading" || run?.state === "matching";
}

/** The latest Match again, asked every 1.5 s while it runs on the server;
 * when it ends, the results and figures it changed are fetched again. */
export function useSatRematchRun() {
  const qc = useQueryClient();
  const q = useQuery({
    queryKey: ["sat", "rematch"],
    queryFn: () => call(api.GET("/v1/admin/sat/rematch")),
    refetchInterval: (q) => (rematchRunning(q.state.data) ? 1_500 : false),
  });
  const running = rematchRunning(q.data);
  const was = useRef(running);
  useEffect(() => {
    if (was.current && !running) void qc.invalidateQueries({ queryKey: ["sat"], predicate: (x) => x.queryKey[1] !== "rematch" });
    was.current = running;
  }, [running, qc]);
  return q;
}

/** Starts Match again on the server (or finds the one under way). */
export function useSatRematch() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => call(api.POST("/v1/admin/sat/rematch", { params: { header: CSRF } })),
    onSuccess: (run) => qc.setQueryData(["sat", "rematch"], run),
  });
}

// ---- The school's statistics (spec 38, the school right) ----

export type SchoolStats = Schemas["SchoolStats"];
export type SchoolPeriod = Schemas["SchoolPeriod"];
export type SchoolMonth = Schemas["SchoolMonth"];
export type SchoolBranch = Schemas["SchoolBranch"];
export type SchoolTeacher = Schemas["SchoolTeacher"];
export type SchoolCount = Schemas["SchoolCount"];

/** A year (0: this one) and a place (all zero: the whole school). */
export function useSchoolStats(year: number, place: Place) {
  return useQuery({
    queryKey: ["school", "stats", year, place],
    queryFn: () =>
      call(
        api.GET("/v1/admin/school", {
          params: { query: { ...(year ? { year } : {}), ...placeQuery(place) } },
        }),
      ),
    placeholderData: keepPreviousData,
    ...untilRead,
  });
}

// ---- Departments, regions and branches (spec 38.5, the school right) ----

/** Where figures are for: a department, an offline region, or one branch. */
export type Place = Schemas["PlaceFilter"];
export type PlaceOptions = Schemas["PlaceOptions"];
export type PlacesListing = Schemas["PlacesListing"];
export type PlacedOffice = PlacesListing["offices"][number];
export type Department = PlacedOffice["department"];

export const EVERYWHERE: Place = { dept: "", region: 0, office: 0 };

/** The place as query parameters, leaving out what is all. */
export const placeQuery = (p: Place) => ({
  ...(p.dept ? { dept: p.dept } : {}),
  ...(p.region > 0 ? { region: p.region } : {}),
  ...(p.office > 0 ? { office: p.office } : {}),
});

export function usePlaces() {
  return useQuery({
    queryKey: ["places"],
    queryFn: () => call(api.GET("/v1/admin/places")),
  });
}

/** A change on the Branches page: both statistics pages follow. */
function usePlacesChange<V>(fn: (v: V) => Promise<PlacesListing>) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: fn,
    onSuccess: (d) => {
      qc.setQueryData(["places"], d);
      void qc.invalidateQueries({ queryKey: ["school"] });
      void qc.invalidateQueries({ queryKey: ["sat"] });
    },
  });
}

export function usePlaceOffice() {
  return usePlacesChange(({ id, department, region }: { id: number; department: Department; region: number | null }) =>
    call(api.PUT("/v1/admin/places/offices/{id}", { params: { header: CSRF, path: { id } }, body: { department, region_id: region } })),
  );
}

export function useAddRegion() {
  return usePlacesChange((name: string) => call(api.POST("/v1/admin/places/regions", { params: { header: CSRF }, body: { name } })));
}

export function useRenameRegion() {
  return usePlacesChange(({ id, name }: { id: number; name: string }) =>
    call(api.PUT("/v1/admin/places/regions/{id}", { params: { header: CSRF, path: { id } }, body: { name } })),
  );
}

export function useDeleteRegion() {
  return usePlacesChange((id: number) => call(api.DELETE("/v1/admin/places/regions/{id}", { params: { header: CSRF, path: { id } } })));
}

// ---- Course grades (spec 40) ----

export type GroupGrades = Schemas["GroupGrades"];
export type GradeStudent = Schemas["GroupGradeStudent"];
export type GradeSettings = Schemas["GradeSettings"];
export type GradeBand = Schemas["GradeBand"];
export type CourseResult = Schemas["CourseResult"];
export type Course = Schemas["Course"];

/** A group's course (its number, or the current one) with each student's grade. */
export function useGroupGrades(groupId: number | undefined, course: number | undefined) {
  return useQuery({
    queryKey: ["grades", groupId, course ?? 0],
    queryFn: () =>
      call(
        api.GET("/v1/admin/grades", {
          params: { query: { group_id: groupId!, course } },
        }),
      ),
    enabled: groupId !== undefined,
    placeholderData: keepPreviousData,
  });
}

export function useGradeSettings() {
  return useQuery({
    queryKey: ["grades", "settings"],
    queryFn: () => call(api.GET("/v1/admin/grades/settings")),
  });
}

/** Changes how grades are made; every group's grades follow. */
export function useSaveGradeSettings() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: Pick<GradeSettings, "weights" | "drop_lowest_monthly" | "scale">) =>
      call(api.PUT("/v1/admin/grades/settings", { params: { header: CSRF }, body })),
    onSuccess: (saved) => {
      qc.setQueryData(["grades", "settings"], saved);
      void qc.invalidateQueries({ queryKey: ["grades"], predicate: (q) => q.queryKey[1] !== "settings" });
    },
  });
}

// --- Courses: the groups' flows and delays (spec 42.6) ----------------------

export type CourseGroup = Schemas["AdminCourseGroup"];
export type CourseGroupDetail = Schemas["AdminCourseGroupDetail"];
export type FlowState = Schemas["FoundationFlowState"];

/** The live courses, for the filter. */
export function useAdminCourses() {
  return useQuery({
    queryKey: ["courses", "list"],
    queryFn: () => call(api.GET("/v1/admin/courses")),
    staleTime: 5 * 60_000,
  });
}

/** Every group of a live course in the admin's branches, with its delay. */
export function useCourseGroups(course: string, office: number | undefined) {
  return useQuery({
    queryKey: ["courses", "groups", course, office],
    queryFn: () =>
      call(api.GET("/v1/admin/courses/groups", { params: { query: { ...(course ? { course } : {}), ...(office ? { office_id: office } : {}) } } })),
    placeholderData: keepPreviousData,
  });
}

/** A group's flow, with its log and extra stops. */
export function useCourseGroup(id: number) {
  return useQuery({
    queryKey: ["courses", "group", id],
    queryFn: () => call(api.GET("/v1/admin/courses/groups/{id}", { params: { path: { id } } })),
  });
}

export type Jump = Schemas["FoundationJump"];

/** The large lesson changes to review (all: the reviewed ones too). */
export function useCourseReviews(all: boolean) {
  return useQuery({
    queryKey: ["courses", "reviews", all],
    queryFn: () => call(api.GET("/v1/admin/courses/reviews", { params: { query: all ? { all: true } : {} } })),
    placeholderData: keepPreviousData,
  });
}

/** Mark a large lesson change reviewed, or undo it. */
export function useJumpAction() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, undo }: { id: number; undo: boolean }) =>
      undo
        ? call(api.POST("/v1/admin/courses/reviews/{id}/undo", { params: { header: CSRF, path: { id } } }))
        : call(api.POST("/v1/admin/courses/reviews/{id}/review", { params: { header: CSRF, path: { id } } })),
    onSuccess: () => void qc.invalidateQueries({ queryKey: ["courses"] }),
  });
}

// The homework check and the parent alerts (spec 43) ----------------------------

export type AttachedTeacher = Schemas["SupportAttachedList"]["teachers"][number];
export type AttachCandidate = Schemas["SupportAttachCandidate"];
export type SupportClash = Schemas["SupportClash"];
export type HomeworkCheckSummary = Schemas["HomeworkCheckSummary"];
export type HomeworkCheck = Schemas["HomeworkCheck"];
export type HomeworkAlert = Schemas["HomeworkAlert"];

/** The teachers a support teacher serves. */
export function useAttached(id: number) {
  return useQuery({
    queryKey: ["support", "attached", id],
    enabled: id !== 0,
    queryFn: () => call(api.GET("/v1/admin/support/teachers/{id}/attached", { params: { path: { id } } })),
  });
}

/** Attach a teacher, or detach one (detach: true). */
export function useAttach(id: number) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ teacher, detach }: { teacher: number; detach?: boolean }) =>
      detach
        ? call(api.DELETE("/v1/admin/support/teachers/{id}/attached/{teacherId}", { params: { header: CSRF, path: { id, teacherId: teacher } } }))
        : call(api.POST("/v1/admin/support/teachers/{id}/attached", { params: { header: CSRF, path: { id } }, body: { teacher_id: teacher } })),
    onSuccess: (d) => {
      qc.setQueryData(["support", "attached", id], d);
      void qc.invalidateQueries({ queryKey: ["support", "teacher", id] }); // its log
      void qc.invalidateQueries({ queryKey: ["support", "attach-candidates"] });
      void qc.invalidateQueries({ queryKey: ["support", "checks"] });
    },
  });
}

export function useAttachCandidates(q: string) {
  return useQuery({
    queryKey: ["support", "attach-candidates", q],
    queryFn: () => call(api.GET("/v1/admin/support/attach-candidates", { params: { query: { q } } })),
    placeholderData: keepPreviousData,
  });
}

export function useSupportClashes() {
  return useQuery({
    queryKey: ["support", "clashes"],
    queryFn: () => call(api.GET("/v1/admin/support/clashes")),
  });
}

export function useHomeworkChecks(day: string, officeId: number | undefined) {
  return useQuery({
    queryKey: ["support", "checks", day, officeId],
    queryFn: () => call(api.GET("/v1/admin/homework/checks", { params: { query: { day, office_id: officeId } } })),
    placeholderData: keepPreviousData,
  });
}

export function useHomeworkCheck(id: string) {
  return useQuery({
    queryKey: ["support", "check", id],
    queryFn: () => call(api.GET("/v1/admin/homework/checks/{checkId}", { params: { path: { checkId: id } } })),
  });
}

export function useHomeworkAlerts(day: string, officeId: number | undefined) {
  return useQuery({
    queryKey: ["support", "alerts", day, officeId],
    queryFn: () => call(api.GET("/v1/admin/homework/alerts", { params: { query: { day, office_id: officeId } } })),
    placeholderData: keepPreviousData,
  });
}

export type HomeworkSettings = Schemas["HomeworkSettings"];
export type HomeworkOfficeGroup = Schemas["HomeworkOfficeGroup"];
export type HomeworkUsage = Schemas["HomeworkUsage"];

/** The homework reminders' switch, the import's switch and limits. */
export function useHomeworkSettings() {
  return useQuery({
    queryKey: ["homework", "settings"],
    queryFn: () => call(api.GET("/v1/admin/homework/settings")),
  });
}

export function useSaveHomeworkSettings() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: Partial<Omit<HomeworkSettings, "updated_by" | "updated_at" | "import_ready" | "used_month">>) =>
      call(api.PUT("/v1/admin/homework/settings", { params: { header: CSRF }, body })),
    onSuccess: (saved) => qc.setQueryData(["homework", "settings"], saved),
  });
}

/** Groups and their homework over the last two weeks (all: also those that always had some). */
export function useHomeworkGroups(office: number | undefined, all: boolean) {
  return useQuery({
    queryKey: ["homework", "groups", office, all],
    queryFn: () => call(api.GET("/v1/admin/homework/groups", { params: { query: { office_id: office, all } } })),
    placeholderData: keepPreviousData,
  });
}

/** Switch the reminder off or on for one group. */
export function useHomeworkReminders() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ group, on }: { group: number; on: boolean }) =>
      call(api.PUT("/v1/admin/homework/groups/{groupId}/reminders", { params: { header: CSRF, path: { groupId: group } }, body: { on } })),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["homework", "groups"] }),
  });
}

export type HomeworkImport = Schemas["HomeworkImport"];

/** The latest readings of teachers' PDFs, and what the office has to solve. */
export function useHomeworkImports() {
  return useInfiniteQuery({
    queryKey: ["homework", "imports"],
    queryFn: ({ pageParam }) => call(api.GET("/v1/admin/homework/imports", { params: { query: { before: pageParam } } })),
    initialPageParam: undefined as number | undefined,
    getNextPageParam: (last) => (last.more ? last.imports.at(-1)?.id : undefined),
    refetchInterval: 60_000,
  });
}

/** The requests of one reading that failed, once they are opened. */
export function useHomeworkFailures(id: number, open: boolean) {
  return useInfiniteQuery({
    queryKey: ["homework", "imports", id, "failures"],
    queryFn: ({ pageParam }) =>
      call(api.GET("/v1/admin/homework/imports/{id}/failures", { params: { path: { id }, query: { before: pageParam } } })),
    initialPageParam: undefined as number | undefined,
    getNextPageParam: (last) => (last.more ? last.failures.at(-1)?.id : undefined),
    enabled: open,
  });
}

/** What reading teachers' PDFs used, by month and teacher. */
export function useHomeworkUsage() {
  return useQuery({
    queryKey: ["homework", "usage"],
    queryFn: () => call(api.GET("/v1/admin/homework/usage")),
  });
}

// ---- The school's employees (spec 44, the staff right) ----

export type Employee = Schemas["Employee"];
export type EmployeeInput = Schemas["EmployeeInput"];
export type EmployeeLink = Schemas["EmployeeLink"];
export type EmployeePerson = Schemas["EmployeePerson"];
export type EmployeesListing = Schemas["EmployeesListing"];

const employeesKey = ["employees"] as const;

/** Everyone on the employees' list, those still working first, with the branches to choose from. */
export function useEmployees() {
  return useQuery({
    queryKey: employeesKey,
    queryFn: () => call(api.GET("/v1/admin/employees")),
  });
}

/** Teachers, HolliHop's employees and panel accounts an employee can be joined to, by name (two letters at least). */
export function useEmployeePeople(q: string) {
  return useQuery({
    queryKey: ["employees", "people", q],
    queryFn: () => call(api.GET("/v1/admin/employees/people", { params: { query: { q } } })),
    enabled: q.length >= 2,
    placeholderData: keepPreviousData,
    staleTime: 30_000,
    retry: false, // a person is waiting on the answer
  });
}

/** After any change: the list (and the people's links) again, the signed-in
 * person's own photo, and the portraits, since a teacher's photo is theirs. */
function afterEmployeeChange(qc: ReturnType<typeof useQueryClient>) {
  void qc.invalidateQueries({ queryKey: employeesKey });
  void qc.invalidateQueries({ queryKey: meKey });
  void qc.invalidateQueries({ queryKey: ["sat"] });
}

/** A change the API answers with the employee: written into the list at once, then everything refetched. */
function useEmployeeWrite<V>(fn: (v: V) => Promise<Employee>) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: fn,
    onSuccess: (e) => {
      qc.setQueryData<EmployeesListing>(employeesKey, (d) =>
        d && {
          ...d,
          employees: d.employees.some((x) => x.id === e.id) ? d.employees.map((x) => (x.id === e.id ? e : x)) : [...d.employees, e],
        },
      );
      afterEmployeeChange(qc);
    },
  });
}

/** Adds an employee (id null) or changes one: the whole record each time. */
export function useSaveEmployee() {
  return useEmployeeWrite(({ id, body }: { id: number | null; body: EmployeeInput }) =>
    call(
      id === null
        ? api.POST("/v1/admin/employees", { params: { header: CSRF }, body })
        : api.PUT("/v1/admin/employees/{id}", { params: { header: CSRF, path: { id } }, body }),
    ),
  );
}

export function useDeleteEmployee() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: number) => call(api.DELETE("/v1/admin/employees/{id}", { params: { header: CSRF, path: { id } } })),
    onSuccess: (_, id) => {
      qc.setQueryData<EmployeesListing>(employeesKey, (d) => d && { ...d, employees: d.employees.filter((x) => x.id !== id) });
      afterEmployeeChange(qc);
    },
  });
}

/** The office says of a number somebody else has too that it is the teacher's, or isn't (theirs null: takes that back). */
export function useSayTeacherPhone() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, phone, theirs }: { id: number; phone: string; theirs: boolean | null }) => {
      const params = { header: CSRF, path: { id } };
      return call(
        theirs === null
          ? api.DELETE("/v1/admin/teachers/{id}/phone-said", { params })
          : api.PUT("/v1/admin/teachers/{id}/phone-said", { params, body: { phone, theirs } }),
      );
    },
    onSuccess: () => qc.invalidateQueries({ queryKey: ["data-quality"] }),
  });
}

/** Takes away the Telegram username a teacher gave for parents. */
export function useRemoveTeacherTelegram() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: number) => call(api.DELETE("/v1/admin/teachers/{id}/telegram-username", { params: { header: CSRF, path: { id } } })),
    onSuccess: () => qc.invalidateQueries({ queryKey: employeesKey }),
  });
}

/** Sets an employee's photo: the picture is sent as it is (a JPEG the page made). A teacher's becomes their portrait. */
export function useSetEmployeePhoto() {
  return useEmployeeWrite(({ id, image }: { id: number; image: Blob }) =>
    call(
      api.PUT("/v1/admin/employees/{id}/photo", {
        params: { header: CSRF, path: { id } },
        body: image as unknown as string,
        bodySerializer: (b: unknown) => b as BodyInit,
        headers: { "Content-Type": image.type || "image/jpeg" },
      }),
    ),
  );
}

/** Takes an employee's photo away, a teacher's portrait with it. */
export function useRemoveEmployeePhoto() {
  return useEmployeeWrite((id: number) => call(api.DELETE("/v1/admin/employees/{id}/photo", { params: { header: CSRF, path: { id } } })));
}
