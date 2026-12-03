// Mirrors slugify() in the backend (internal/api/admin_handlers.go) for the preview in the tenant dialog.
export function slugify(name: string): string {
  let s = name.trim().toLowerCase().replace(/^https?:\/\//, "").replace(/^www\./, "");
  const i = s.search(/[./]/);
  if (i > 0 && !s.slice(0, i).includes(" ")) s = s.slice(0, i);
  s = s.replace(/ä/g, "ae").replace(/ö/g, "oe").replace(/ü/g, "ue").replace(/ß/g, "ss");
  s = s.replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "").slice(0, 40).replace(/-+$/, "");
  return s.length < 2 ? `org-${s}` : s;
}

/** Same rule as slugRe in the backend: 2–40 characters, DNS label, no hyphen at the edges. */
export const validSlug = (s: string) => /^[a-z0-9][a-z0-9-]{0,38}[a-z0-9]$/.test(s);
