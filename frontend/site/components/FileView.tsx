import { formatBytes, type SiteTexts } from "../i18n.ts";
import type { LightboxItem } from "../kdocAdapter.ts";
import type { DocPayload } from "../types.ts";

interface FileViewProps {
  doc: DocPayload;
  texts: SiteTexts;
  onOpenLightbox: (item: LightboxItem, items?: LightboxItem[], index?: number) => void;
}

export function FileView({ doc, texts, onOpenLightbox }: FileViewProps) {
  const file = doc.file;
  const mime = (file?.mime_type ?? "").toLowerCase();
  const hasUrl = Boolean(file && !file.missing && file.url);
  const isImage = hasUrl && mime.startsWith("image/");
  const isAudio = hasUrl && mime.startsWith("audio/");
  const isVideo = hasUrl && mime.startsWith("video/");

  return (
    <div className="gota-site-file">
      {!hasUrl && (
        <div className="gota-site-placeholder" role="status">
          {texts.fileMissing}
        </div>
      )}
      <div className="gota-site-file-card">
        <div className="gota-site-file-head">
          <div className="gota-site-file-name">{file?.filename || doc.title}</div>
          {hasUrl && (
            <a
              className="gota-site-btn gota-site-btn-primary"
              href={file!.url}
              download={file?.filename || true}
            >
              {texts.download}
            </a>
          )}
        </div>
        <dl className="gota-site-file-meta">
          <div>
            <dt>{texts.fileMetaType}</dt>
            <dd>{file?.doc_type || doc.doc_type || "file"}</dd>
          </div>
          {file?.mime_type && (
            <div>
              <dt>{texts.fileMetaMime}</dt>
              <dd>{file.mime_type}</dd>
            </div>
          )}
          {file?.byte_size !== undefined && file.byte_size > 0 && (
            <div>
              <dt>{texts.fileMetaSize}</dt>
              <dd>{formatBytes(file.byte_size)}</dd>
            </div>
          )}
          {file?.sha256 && (
            <div>
              <dt>{texts.fileMetaSha256}</dt>
              <dd className="gota-site-mono">{file.sha256.slice(0, 16)}…</dd>
            </div>
          )}
        </dl>
      </div>

      {isImage && (
        <figure className="gota-site-file-preview">
          <img
            src={file!.url}
            alt={file?.filename || doc.title}
            className="gota-site-inline-img"
            onClick={() =>
              onOpenLightbox({
                src: file!.url!,
                alt: file?.filename || doc.title,
              })
            }
          />
        </figure>
      )}
      {isAudio && (
        <div className="gota-site-file-preview">
          <audio controls preload="metadata" src={file!.url} className="gota-site-media" />
        </div>
      )}
      {isVideo && (
        <div className="gota-site-file-preview">
          <video controls preload="metadata" src={file!.url} className="gota-site-media" />
        </div>
      )}

      {file?.excerpt && (
        <section className="gota-site-file-excerpt">
          <h2>{texts.fileExcerptTitle}</h2>
          <pre>{file.excerpt}</pre>
        </section>
      )}
    </div>
  );
}
