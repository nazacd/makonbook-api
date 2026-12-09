import { getDocument, GlobalWorkerOptions, type PDFDocumentProxy } from 'pdfjs-dist';
import workerUrl from 'pdfjs-dist/build/pdf.worker.min.mjs?url';
import { useEffect, useRef, useState } from 'react';

// A certificate's PDF drawn with pdf.js, a canvas a page. The API sends the
// file with a sandbox policy, under which Chrome's own viewer refuses to
// show it; drawn here, nothing in the file runs either. Loaded only on the
// certificate's page, keyed by the file's address.

GlobalWorkerOptions.workerSrc = workerUrl;

export default function PdfView({ url, label }: { url: string; label: string }) {
  const [doc, setDoc] = useState<PDFDocumentProxy | null>(null);
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    let gone = false;
    let task: ReturnType<typeof getDocument> | null = null;
    fetch(url, { credentials: 'same-origin' })
      .then((r) => (r.ok ? r.arrayBuffer() : Promise.reject(new Error(String(r.status)))))
      .then((buf) => {
        if (gone) return;
        task = getDocument({ data: new Uint8Array(buf), useWasm: false });
        return task.promise.then((d) => !gone && setDoc(d));
      })
      .catch(() => !gone && setFailed(true));
    return () => {
      gone = true;
      void task?.destroy();
    };
  }, [url]);
  if (failed) return <p className="small muted sat-file-note">The PDF can’t be drawn here. Download it to open it.</p>;
  if (!doc) return <p className="small muted sat-file-note">Opening the PDF…</p>;
  return (
    <div className="sat-pdf" aria-label={label}>
      {Array.from({ length: Math.min(doc.numPages, 4) }, (_, i) => (
        <Page key={i} doc={doc} n={i + 1} />
      ))}
      {doc.numPages > 4 && <p className="small muted sat-file-note">{doc.numPages - 4} more pages: download it to see them.</p>}
    </div>
  );
}

function Page({ doc, n }: { doc: PDFDocumentProxy; n: number }) {
  const ref = useRef<HTMLCanvasElement>(null);
  const [width, setWidth] = useState(0);
  useEffect(() => {
    const el = ref.current?.parentElement;
    if (!el) return;
    setWidth(el.clientWidth);
    const ro = new ResizeObserver(() => setWidth(el.clientWidth));
    ro.observe(el);
    return () => ro.disconnect();
  }, []);
  useEffect(() => {
    const canvas = ref.current;
    if (!canvas || width === 0) return;
    let gone = false;
    let cancel = () => {};
    void doc.getPage(n).then((page) => {
      if (gone) return;
      const base = page.getViewport({ scale: 1 });
      const scale = (width / base.width) * Math.min(window.devicePixelRatio || 1, 2);
      const viewport = page.getViewport({ scale });
      canvas.width = Math.floor(viewport.width);
      canvas.height = Math.floor(viewport.height);
      canvas.style.width = `${width}px`;
      canvas.style.height = `${Math.floor((viewport.height / viewport.width) * width)}px`;
      const task = page.render({ canvas, viewport });
      cancel = () => task.cancel();
      task.promise.catch(() => undefined);
    });
    return () => {
      gone = true;
      cancel();
    };
  }, [doc, n, width]);
  return <canvas ref={ref} className="sat-pdf-page" />;
}
