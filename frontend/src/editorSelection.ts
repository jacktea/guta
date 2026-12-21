// Editor selection -> KDoc block ID capture for AI selected-block context.

function closestBlockID(root: ParentNode | null, node: Node | null): string {
  if (!root || !node) return "";
  let element: Element | null = null;
  if (node.nodeType === 3) {
    element = (node as Text).parentElement;
  } else if (node.nodeType === 1) {
    element = node as Element;
  }
  if (!element || typeof element.closest !== "function") return "";
  const block = element.closest("[data-block-id]");
  if (!block || !root.contains(block)) return "";
  return (block.getAttribute("data-block-id") ?? "").trim();
}

/**
 * Returns the unique KDoc block IDs touched by the current DOM selection
 * (anchor/focus blocks) inside the editor host root.
 */
export function selectedBlockIdsFromSelection(
  root: ParentNode | null,
  selection: Selection | null,
): string[] {
  if (!root || !selection) return [];
  const ids: string[] = [];
  const add = (id: string) => {
    if (id && !ids.includes(id)) ids.push(id);
  };
  add(closestBlockID(root, selection.anchorNode ?? null));
  add(closestBlockID(root, selection.focusNode ?? null));
  if (ids.length === 0 && selection.rangeCount > 0) {
    const range = selection.getRangeAt(0);
    add(closestBlockID(root, range.startContainer ?? null));
    add(closestBlockID(root, range.endContainer ?? null));
  }
  return ids;
}
