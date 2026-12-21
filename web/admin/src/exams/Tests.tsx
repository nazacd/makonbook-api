import { FileText, Upload } from 'lucide-react';
import { useMemo, useRef, useState, type FormEvent } from 'react';
import { Link, useNavigate } from 'react-router';

import { useExamTests, useImportExamTest, type ExamTestSummary } from '../api/hooks';
import { Empty, ErrorNotice, Loading, Notice, PageIcon } from '../components/ui';
import { msg, t, tn } from '../i18n';
import { dateTime } from '../lib/dates';
import { KIND, SUBJECT, type ExamKind } from './common';
import { JobLine, kindsText, TestStateChip } from './testParts';

// The examiners' test library (spec 40.5): every paper an exam can be sat
// on, imported from a PDF (Claude reads, redraws, solves and lays it out)
// or moved in from the old exam variants. Only the exams right sees it.

type Show = 'all' | 'review' | 'ready' | 'used' | 'importing';

const SHOW: { id: Show; label: string; test: (t: ExamTestSummary) => boolean }[] = [
  { id: 'all', label: msg('All'), test: () => true },
  { id: 'review', label: msg('To review'), test: (x) => !x.used_by && x.state === 'review' },
  { id: 'ready', label: msg('Ready'), test: (x) => !x.used_by && x.state === 'ready' },
  { id: 'used', label: msg('In sittings'), test: (x) => !!x.used_by },
  { id: 'importing', label: msg('Importing'), test: (x) => x.state === 'importing' || x.state === 'failed' },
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
    (x) =>
      SHOW.find((s) => s.id === show)!.test(x) &&
      (!subject || x.subject === subject) &&
      (!needle || `${x.code} ${x.title} ${x.level}`.toLowerCase().includes(needle)),
  );
  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>
            <PageIcon icon={FileText} />
            {t('Tests')}
          </h1>
          <p className="muted">
            {t('The tests the exams are sat on, for the examiners alone: teachers and students only ever see results.')}{' '}
            {t('Import a PDF and Claude reads every question, solves each twice and lays the test out as SATMAKON’s booklet with its answer sheet and a key.')}{' '}
            {t('You check what it flagged, then approve it; a ready test can be chosen for one sitting.')}
          </p>
        </div>
        {list.data?.can_import && !importing && (
          <button className="btn" onClick={() => setImporting(true)}>
            <Upload size={15} aria-hidden /> {t('Import a PDF')}
          </button>
        )}
      </div>
      {list.data && !list.data.can_import && (
        <Notice tone="warning" title={t('Importing is off on this server')}>
          {t('It needs Claude, the private bucket and the typesetter.')}{' '}
          {t('The tests already here can still be reviewed and chosen; ask the developer to switch importing on.')}
        </Notice>
      )}
      {importing && <ImportForm onCancel={() => setImporting(false)} />}
      {tests.length > 0 && (
        <div className="toolbar" style={{ flexWrap: 'wrap' }}>
          <div className="seg seg-scroll" role="tablist" aria-label={t('Which tests')}>
            {SHOW.map((s) => (
              <button key={s.id} type="button" role="tab" aria-selected={show === s.id} className={show === s.id ? 'on' : ''} onClick={() => setShow(s.id)}>
                {t(s.label)}
                <span className="count">{tests.filter(s.test).length}</span>
              </button>
            ))}
          </div>
          <label>
            <span className="visually-hidden">{t('Subject')}</span>
            <select className="select" value={subject} onChange={(e) => setSubject(e.target.value as typeof subject)}>
              <option value="">{t('Both subjects')}</option>
              <option value="english">{t(SUBJECT.english)}</option>
              <option value="math">{t(SUBJECT.math)}</option>
            </select>
          </label>
          <label>
            <span className="visually-hidden">{t('Find a test')}</span>
            <input className="input" type="search" placeholder={t('Code, title or level')} value={q} onChange={(e) => setQ(e.target.value)} />
          </label>
        </div>
      )}
      {list.isPending ? (
        <Loading />
      ) : list.isError ? (
        <ErrorNotice error={list.error} />
      ) : shown.length === 0 ? (
        <div className="table-wrap">
          <Empty>{tests.length === 0 ? t('No tests yet. Import the first one from a PDF.') : t('No test matches.')}</Empty>
        </div>
      ) : (
        <div className="table-wrap">
          <table>
            <thead>
              <tr>
                <th>{t('Test')}</th>
                <th className="wide-only">{t('Subject')}</th>
                <th className="wide-only">{t('Suits')}</th>
                <th className="num">{t('Questions')}</th>
                <th>{t('Where it stands')}</th>
                <th className="wide-only">{t('Added')}</th>
              </tr>
            </thead>
            <tbody>
              {shown.map((x) => (
                <tr key={x.id}>
                  <td>
                    <Link to={`/exams/tests/${x.id}`}>{x.code}</Link>
                    <div className="small">{x.title}</div>
                    <div className="faint small">
                      {x.level}
                      <span className="narrow-only">
                        {x.level ? ', ' : ''}
                        {t(SUBJECT[x.subject])}
                      </span>
                    </div>
                  </td>
                  <td className="wide-only">{t(SUBJECT[x.subject])}</td>
                  <td className="small wide-only">{kindsText(x.kinds)}</td>
                  <td className="num tabular">
                    {x.counts.questions}
                    {x.counts.flagged > 0 && <div className="small" style={{ color: 'var(--warning)' }}>{tn(x.counts.flagged, '{n} flagged', '{n} flagged')}</div>}
                  </td>
                  <td style={{ minWidth: 170 }}>
                    <div className="stack" style={{ gap: 6 }}>
                      <div>
                        <TestStateChip t={x} />
                      </div>
                      {x.job?.open && <JobLine job={x.job} />}
                      {x.used_by && (
                        <Link className="small" to={`/exams/sessions/${x.used_by.session_id}`}>
                          {x.used_by.exam}
                        </Link>
                      )}
                    </div>
                  </td>
                  <td className="small wide-only">
                    {dateTime(x.created_at)}
                    <div className="faint">{x.source === 'variant' ? t('An old exam variant') : x.created_by}</div>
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
      <b>{t('Import a PDF')}</b>
      <p className="small muted" style={{ margin: 0 }}>
        {t('A whole test as one PDF, up to {mb} MB and 160 pages; with its answer key at the end if it has one, which Claude then checks its own solutions against.', { mb: MAX_MB })}{' '}
        {t('It runs in the background, so you can leave this page; the test opens for review when it is done.')}
      </p>
      <div className="field">
        <label htmlFor="t-file">{t('The PDF')}</label>
        <input
          ref={input}
          id="t-file"
          className="input"
          type="file"
          accept="application/pdf,.pdf"
          required
          onChange={(e) => setFile(e.target.files?.[0] ?? null)}
        />
        {tooBig && <span className="field-error">{t('This file is larger than {mb} MB.', { mb: MAX_MB })}</span>}
        {notPdf && <span className="field-error">{t('Choose a PDF.')}</span>}
      </div>
      <div className="grid-3">
        <div className="field">
          <span className="label" id="t-subject">
            {t('Subject')}
          </span>
          <div className="seg" role="radiogroup" aria-labelledby="t-subject">
            {(['english', 'math'] as const).map((s) => (
              <button key={s} type="button" role="radio" aria-checked={subject === s} className={subject === s ? 'on' : ''} onClick={() => setSubject(s)}>
                {t(SUBJECT[s])}
              </button>
            ))}
          </div>
        </div>
        <div className="field">
          <label htmlFor="t-title">{t('Title')}</label>
          <input id="t-title" className="input" maxLength={120} value={title} onChange={(e) => setTitle(e.target.value)} placeholder={file ? file.name.replace(/\.pdf$/i, '') : t('The file’s name')} />
        </div>
        <div className="field">
          <label htmlFor="t-level">{t('Level')}</label>
          {/* i18n-ignore: a level as the school names them */}
          <input id="t-level" className="input" maxLength={40} value={level} onChange={(e) => setLevel(e.target.value)} placeholder="Foundation" />
        </div>
      </div>
      <fieldset className="field" style={{ border: 0, padding: 0, margin: 0 }}>
        <legend className="label">{t('Suits (none: any exam)')}</legend>
        <div className="toolbar">
          {(Object.keys(KIND) as ExamKind[]).map((k) => (
            <label key={k} className="check">
              <input type="checkbox" checked={kinds.includes(k)} onChange={(e) => setKinds((ks) => (e.target.checked ? [...ks, k] : ks.filter((x) => x !== k)))} />{' '}
              {t(KIND[k])}
            </label>
          ))}
        </div>
      </fieldset>
      {send.isError && <ErrorNotice error={send.error} title={t('Not imported')} />}
      <div className="toolbar">
        <button className="btn" type="submit" disabled={send.isPending || !file || !subject || tooBig || notPdf}>
          {send.isPending ? t('Uploading…') : t('Import')}
        </button>
        <button className="btn secondary" type="button" onClick={onCancel}>
          {t('Cancel')}
        </button>
        {!subject && file && <span className="small muted">{t('Choose the subject.')}</span>}
      </div>
    </form>
  );
}
