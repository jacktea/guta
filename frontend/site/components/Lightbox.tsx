import { useEffect } from "react";
import type { SiteTexts } from "../i18n.ts";
import type { LightboxItem } from "../kdocAdapter.ts";
import { IconClose } from "./Icons.tsx";

interface LightboxProps {
  item: LightboxItem | null;
  texts: SiteTexts;
  onClose: () => void;
}

export function Lightbox({ item, texts, onClose }: LightboxProps) {
  useEffect(() => {
    if (!item) return;
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape") onClose();
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [item, onClose]);

  if (!item) return null;

  return (
    <div className="gota-modal-backdrop gota-lightbox" role="dialog" aria-modal="true" onClick={onClose}>
      <button
        type="button"
        className="gota-lightbox-close gota-site-btn"
        onClick={onClose}
        aria-label={texts.lightboxClose}
        title={texts.lightboxClose}
      >
        <IconClose size={18} />
      </button>
      <img
        src={item.src}
        alt={item.alt}
        className="gota-lightbox-img"
        onClick={(e) => e.stopPropagation()}
      />
    </div>
  );
}
