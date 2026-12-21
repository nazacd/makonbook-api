import { getDocument, GlobalWorkerOptions, type PDFDocumentProxy } from 'pdfjs-dist';
import workerUrl from 'pdfjs-dist/build/pdf.worker.min.mjs?url';
import { useEffect, useRef, useState } from 'react';

import { t, tn } from '../i18n';

// A PDF drawn with pdf.js, a canvas a page. The API sends its files with a
// sandbox policy, under which Chrome's own viewer refuses to show them;
// drawn here, nothing in the file runs either. Loaded only on the pages that
// show one (lazily), keyed by the file's address. Pages are drawn as they
// come near the view, so a long booklet opens at once. Key it by the
// address: a new file is a new viewer.

GlobalWorkerOptions.workerSrc = workerUrl;

/** goTo scrolls to a page; `at` makes the same page asked again scroll again. */
export type PdfGoTo = { page: number; at: number };

export default function PdfView({ url, label, max, goTo, className = 'sat-pdf' }: { url: string; label: string; max?: number; goTo?: PdfGoTo | null; className?: string }) {
  const [doc, setDoc] = useState<PDFDocumentProxy | null>(null);
  const [ratio, setRatio] = useState(1.294); // height over width: US Letter until page 1 says
  const [failed, setFailed] = useState(false);
  const box = useRef<HTMLDivElement>(null);
  useEffect(() => {
    let gone = false;
    let task: ReturnType<typeof getDocument> | null = null;
    fetch(url, { credentials: 'same-origin' })
      .then((r) => (r.ok ? r.arrayBuffer() : Promise.reject(new Error(String(r.status)))))
      .then((buf) => {
        if (gone) return;
        task = getDocument({ data: new Uint8Array(buf), useWasm: false });
        return task.promise.then(async (d) => {
          const first = (await d.getPage(1)).getViewport({ scale: 1 });
          if (gone) return;
          setRatio(first.height / first.width);
          setDoc(d);
        });
      })
      .catch(() => !gone && setFailed(true));
    return () => {
      gone = true;
      void task?.destroy();
    };
  }, [url]);
  useEffect(() => {
    if (!doc || !goTo) return;
    box.current?.querySelector(`[data-page="${goTo.page}"]`)?.scrollIntoView({ block: 'start', behavior: 'smooth' });
  }, [doc, goTo]);
  if (failed) return <p className="small muted sat-file-note">{t('The PDF can’t be drawn here. Download it to open it.')}</p>;
  if (!doc) return <p className="small muted sat-file-note">{t('Opening the PDF…')}</p>;
  const shown = Math.min(doc.numPages, max ?? doc.numPages);
  return (
    <div ref={box} className={className} aria-label={label}>
      {Array.from({ length: shown }, (_, i) => (
        <Page key={i} doc={doc} n={i + 1} ratio={ratio} />
      ))}
      {doc.numPages > shown && <p className="small muted sat-file-note">{tn(doc.numPages - shown, '{n} more page: download it to see it.', '{n} more pages: download it to see them.')}</p>}
    </div>
  );
}

function Page({ doc, n, ratio }: { doc: PDFDocumentProxy; n: number; ratio: number }) {
  // Each page sits in its own box and is measured there, so pages laid side by side keep their shape.
  const box = useRef<HTMLDivElement>(null);
  const ref = useRef<HTMLCanvasElement>(null);
  const [width, setWidth] = useState(0);
  const [near, setNear] = useState(false);
  useEffect(() => {
    const el = box.current;
    if (!el) return;
    setWidth(el.clientWidth);
    const ro = new ResizeObserver(() => setWidth(el.clientWidth));
    ro.observe(el);
    const io = new IntersectionObserver((es) => es.some((e) => e.isIntersecting) && setNear(true), { rootMargin: '900px 0px' });
    io.observe(el);
    return () => {
      ro.disconnect();
      io.disconnect();
    };
  }, []);
  useEffect(() => {
    const canvas = ref.current;
    if (!canvas || width === 0 || !near) return;
    let gone = false;
    let cancel = () => {};
    void doc.getPage(n).then((page) => {
      if (gone) return;
      const base = page.getViewport({ scale: 1 });
      const scale = (width / base.width) * Math.min(window.devicePixelRatio || 1, 2);
      const viewport = page.getViewport({ scale });
      canvas.width = Math.floor(viewport.width);
      canvas.height = Math.floor(viewport.height);
      const task = page.render({ canvas, viewport });
      cancel = () => task.cancel();
      task.promise.catch(() => undefined);
    });
    return () => {
      gone = true;
      cancel();
    };
  }, [doc, n, width, near]);
  return (
    <div ref={box} className="pdf-page-box" data-page={n}>
      <canvas ref={ref} className="sat-pdf-page" aria-label={t('Page {n}', { n })} style={{ width: '100%', height: width ? Math.floor(width * ratio) : undefined }} />
    </div>
  );
}
