import { FileText, Upload } from 'lucide-react';
import { useMemo, useRef, useState, type FormEvent } from 'react';
import { Link, useNavigate } from 'react-router';

import { useExamTests, useImportExamTest, type ExamTestSummary } from '../api/hooks';
import { Empty, ErrorNotice, Loading, Notice, PageIcon } from '../components/ui';
import { dateTime } from '../lib/dates';
import { KIND, SUBJECT, type ExamKind } from './common';
import { JobLine, kindsText, TestStateChip } from './testParts';

// The examiners' test library (spec 40.5): every paper an exam can be sat
// on, imported from a PDF (Claude reads, redraws, solves and lays it out)
// or moved in from the old exam variants. Only the exams right sees it.

type Show = 'all' | 'review' | 'ready' | 'used' | 'importing';

const SHOW: { id: Show; label: string; test: (t: ExamTestSummary) => boolean }[] = [
  { id: 'all', label: 'All', test: () => true },
  { id: 'review', label: 'To review', test: (t) => !t.used_by && t.state === 'review' },
  { id: 'ready', label: 'Ready', test: (t) => !t.used_by && t.state === 'ready' },
  { id: 'used', label: 'In sittings', test: (t) => !!t.used_by },
  { id: 'importing', label: 'Importing', test: (t) => t.state === 'importing' || t.state === 'failed' },
];

export function TestsPage() {
  const list = useExamTests();
  const tests = useMemo(() => list.data?.tests ?? [], [list.data]);
  const [show, setShow] = useState<Show>('all');
  const [subject, setSubject] = useState<'' | 'english' | 'math'>('');
  const [q, setQ] = useState('');
  const [importing, setImporting] = useState(false);
  const needle = q.trim().toLowerCase();
  const shown = tests.filter(
    (t) =>
      SHOW.find((s) => s.id === show)!.test(t) &&
      (!subject || t.subject === subject) &&
      (!needle || `${t.code} ${t.title} ${t.level}`.toLowerCase().includes(needle)),
  );
  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>
            <PageIcon icon={FileText} />
            Tests
          </h1>
          <p className="muted">
            The papers the exams are sat on, for the examiners alone: teachers and students only ever see results. Import a PDF and Claude reads every
            question, solves each twice and lays the test out as SATMAKON’s booklet with its answer sheet and a key. You check what it flagged, then approve
            it; a ready test can be chosen for one sitting.
          </p>
        </div>
        {list.data?.can_import && !importing && (
          <button className="btn" onClick={() => setImporting(true)}>
            <Upload size={15} aria-hidden /> Import a PDF
          </button>
        )}
      </div>
      {list.data && !list.data.can_import && (
        <Notice tone="warning" title="Importing is off on this server">
          It needs Claude, the private bucket and the typesetter. The tests already here can still be reviewed and chosen; ask the developer to switch
          importing on.
        </Notice>
      )}
      {importing && <ImportForm onCancel={() => setImporting(false)} />}
      {tests.length > 0 && (
        <div className="toolbar" style={{ flexWrap: 'wrap' }}>
          <div className="seg seg-scroll" role="tablist" aria-label="Which tests">
            {SHOW.map((s) => (
              <button key={s.id} type="button" role="tab" aria-selected={show === s.id} className={show === s.id ? 'on' : ''} onClick={() => setShow(s.id)}>
                {s.label}
                <span className="count">{tests.filter(s.test).length}</span>
              </button>
            ))}
          </div>
          <label>
            <span className="visually-hidden">Subject</span>
            <select className="select" value={subject} onChange={(e) => setSubject(e.target.value as typeof subject)}>
              <option value="">Both subjects</option>
              <option value="english">{SUBJECT.english}</option>
              <option value="math">{SUBJECT.math}</option>
            </select>
          </label>
          <label>
            <span className="visually-hidden">Find a test</span>
            <input className="input" type="search" placeholder="Code, title or level" value={q} onChange={(e) => setQ(e.target.value)} />
          </label>
        </div>
      )}
      {list.isPending ? (
        <Loading />
      ) : list.isError ? (
        <ErrorNotice error={list.error} />
      ) : shown.length === 0 ? (
        <div className="table-wrap">
          <Empty>{tests.length === 0 ? 'No tests yet. Import the first one from a PDF.' : 'No test matches.'}</Empty>
        </div>
      ) : (
        <div className="table-wrap">
          <table>
            <thead>
              <tr>
                <th>Test</th>
                <th className="wide-only">Subject</th>
                <th className="wide-only">Suits</th>
                <th className="num">Questions</th>
                <th>Where it stands</th>
                <th className="wide-only">Added</th>
              </tr>
            </thead>
            <tbody>
              {shown.map((t) => (
                <tr key={t.id}>
                  <td>
                    <Link to={`/exams/tests/${t.id}`}>{t.code}</Link>
                    <div className="small">{t.title}</div>
                    <div className="faint small">
                      {t.level}
                      <span className="narrow-only">
                        {t.level ? ', ' : ''}
                        {SUBJECT[t.subject]}
                      </span>
                    </div>
                  </td>
                  <td className="wide-only">{SUBJECT[t.subject]}</td>
                  <td className="small wide-only">{kindsText(t.kinds)}</td>
                  <td className="num tabular">
                    {t.counts.questions}
                    {t.counts.flagged > 0 && <div className="small" style={{ color: 'var(--warning)' }}>{t.counts.flagged} flagged</div>}
                  </td>
                  <td style={{ minWidth: 170 }}>
                    <div className="stack" style={{ gap: 6 }}>
                      <div>
                        <TestStateChip t={t} />
                      </div>
                      {t.job?.open && <JobLine job={t.job} />}
                      {t.used_by && (
                        <Link className="small" to={`/exams/sessions/${t.used_by.session_id}`}>
                          {t.used_by.exam}
                        </Link>
                      )}
                    </div>
                  </td>
                  <td className="small wide-only">
                    {dateTime(t.created_at)}
                    <div className="faint">{t.source === 'variant' ? 'An old exam variant' : t.created_by}</div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}

const MAX_MB = 40;

function ImportForm({ onCancel }: { onCancel: () => void }) {
  const send = useImportExamTest();
  const navigate = useNavigate();
  const input = useRef<HTMLInputElement>(null);
  const [file, setFile] = useState<File | null>(null);
  const [subject, setSubject] = useState<'english' | 'math' | ''>('');
  const [title, setTitle] = useState('');
  const [level, setLevel] = useState('');
  const [kinds, setKinds] = useState<ExamKind[]>([]);
  const tooBig = !!file && file.size > MAX_MB * 1024 * 1024;
  const notPdf = !!file && file.type !== 'application/pdf' && !file.name.toLowerCase().endsWith('.pdf');
  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (!file || !subject || tooBig || notPdf) return;
    send.mutate({ file, subject, title, level, kinds }, { onSuccess: (t) => void navigate(`/exams/tests/${t.id}`) });
  };
  return (
    <form className="card stack" onSubmit={submit}>
      <b>Import a PDF</b>
      <p className="small muted" style={{ margin: 0 }}>
        A whole test as one PDF, up to {MAX_MB} MB and 160 pages; with its answer key at the end if it has one, which Claude then checks its own solutions
        against. It runs in the background, so you can leave this page; the test opens for review when it is done.
      </p>
      <div className="field">
        <label htmlFor="t-file">The PDF</label>
        <input
          ref={input}
          id="t-file"
          className="input"
          type="file"
          accept="application/pdf,.pdf"
          required
          onChange={(e) => setFile(e.target.files?.[0] ?? null)}
        />
        {tooBig && <span className="field-error">This file is larger than {MAX_MB} MB.</span>}
        {notPdf && <span className="field-error">Choose a PDF.</span>}
      </div>
      <div className="grid-3">
        <div className="field">
          <span className="label" id="t-subject">
            Subject
          </span>
          <div className="seg" role="radiogroup" aria-labelledby="t-subject">
            {(['english', 'math'] as const).map((s) => (
              <button key={s} type="button" role="radio" aria-checked={subject === s} className={subject === s ? 'on' : ''} onClick={() => setSubject(s)}>
                {SUBJECT[s]}
              </button>
            ))}
          </div>
        </div>
        <div className="field">
          <label htmlFor="t-title">Title</label>
          <input id="t-title" className="input" maxLength={120} value={title} onChange={(e) => setTitle(e.target.value)} placeholder={file ? file.name.replace(/\.pdf$/i, '') : 'The file’s name'} />
        </div>
        <div className="field">
          <label htmlFor="t-level">Level</label>
          <input id="t-level" className="input" maxLength={40} value={level} onChange={(e) => setLevel(e.target.value)} placeholder="Foundation" />
        </div>
      </div>
      <fieldset className="field" style={{ border: 0, padding: 0, margin: 0 }}>
        <legend className="label">Suits (none: any exam)</legend>
        <div className="toolbar">
          {(Object.keys(KIND) as ExamKind[]).map((k) => (
            <label key={k} className="check">
              <input type="checkbox" checked={kinds.includes(k)} onChange={(e) => setKinds((ks) => (e.target.checked ? [...ks, k] : ks.filter((x) => x !== k)))} />{' '}
              {KIND[k]}
            </label>
          ))}
        </div>
      </fieldset>
      {send.isError && <ErrorNotice error={send.error} title="Not imported" />}
      <div className="toolbar">
        <button className="btn" type="submit" disabled={send.isPending || !file || !subject || tooBig || notPdf}>
          {send.isPending ? 'Uploading…' : 'Import'}
        </button>
        <button className="btn secondary" type="button" onClick={onCancel}>
          Cancel
        </button>
        {!subject && file && <span className="small muted">Choose the subject.</span>}
      </div>
    </form>
  );
}
