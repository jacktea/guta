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
    <div className="guta-site-file">
      {!hasUrl && (
        <div className="guta-site-placeholder" role="status">
          {texts.fileMissing}
        </div>
      )}
      <div className="guta-site-file-card">
        <div className="guta-site-file-head">
          <div className="guta-site-file-name">{file?.filename || doc.title}</div>
          {hasUrl && (
            <a
              className="guta-site-btn guta-site-btn-primary"
              href={file!.url}
              download={file?.filename || true}
            >
              {texts.download}
            </a>
          )}
        </div>
        <dl className="guta-site-file-meta">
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
              <dd className="guta-site-mono">{file.sha256.slice(0, 16)}…</dd>
            </div>
          )}
        </dl>
      </div>

      {isImage && (
        <figure className="guta-site-file-preview">
          <img
            src={file!.url}
            alt={file?.filename || doc.title}
            className="guta-site-inline-img"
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
        <div className="guta-site-file-preview">
          <audio controls preload="metadata" src={file!.url} className="guta-site-media" />
        </div>
      )}
      {isVideo && (
        <div className="guta-site-file-preview">
          <video controls preload="metadata" src={file!.url} className="guta-site-media" />
        </div>
      )}

      {file?.excerpt && (
        <section className="guta-site-file-excerpt">
          <h2>{texts.fileExcerptTitle}</h2>
          <pre>{file.excerpt}</pre>
        </section>
      )}
    </div>
  );
}
