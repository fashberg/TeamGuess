import type { Page, Route } from "@playwright/test";

// Mocked family API (§8.1 JSON shapes) for frontend tests that must not depend on the backend's family data:
// the logged-in dev user becomes "Sabine Weber" of a small family (subset of the familydemo fixture).
// Writes are kept in memory so add-person / add-relation flows update lists, to-dos and points.

type G = "m" | "f" | "x";
interface P { id: string; kind: "person" | "pet"; givenName: string; surname: string; maidenName?: string; nickname?: string; showNickname?: boolean; gender: G; birthDate?: string | null;
  deathDate?: string | null; residence?: string; profession?: string; species?: string; userId?: string | null; generation?: number; kinship?: string; confirmed?: boolean }
interface R { id: string; kind: "parent" | "partner" | "godparent" | "owner" | "sibling"; aId: string; bId: string; status?: "current" | "former"; married?: boolean;
  civilDate?: string | null; churchDate?: string | null; createdBy?: { id: string; name: string }; confirmed?: boolean;
  witnesses?: string[] } // wedding witnesses (person ids) of a marriage

const persons: P[] = [
  { id: "p-helga", kind: "person", givenName: "Helga", surname: "Brandt", maidenName: "Krüger", gender: "f", birthDate: "1931-04-02", deathDate: "2015-11-20", generation: 0, kinship: "deine Großmutter", residence: "Kassel", profession: "Hausfrau" },
  { id: "p-werner", kind: "person", givenName: "Werner", surname: "Brandt", gender: "m", birthDate: "1928-01-15", deathDate: "2009-06-03", generation: 0, kinship: "dein Großvater", profession: "Schlosser" },
  { id: "p-monika", kind: "person", givenName: "Monika", surname: "Hoffmann", maidenName: "Brandt", gender: "f", birthDate: "1955-08-12", generation: 1, kinship: "deine Mutter", residence: "Kassel", profession: "Buchhalterin" },
  { id: "p-klaus", kind: "person", givenName: "Klaus", surname: "Hoffmann", gender: "m", birthDate: "1953-02-27", generation: 1, kinship: "dein Vater", residence: "Kassel", profession: "Elektromeister" },
  { id: "p-bernd", kind: "person", givenName: "Bernd", surname: "Brandt", gender: "m", birthDate: "1958-10-05", generation: 1, kinship: "dein Onkel", residence: "Göttingen", profession: "Lehrer" },
  { id: "p-ute", kind: "person", givenName: "Ute", surname: "Brandt", maidenName: "Sommer", gender: "f", birthDate: "1960-03-19", generation: 1, kinship: "deine Patentante", residence: "Göttingen", profession: "Apothekerin" },
  { id: "p-sabine", kind: "person", givenName: "Sabine", surname: "Weber", maidenName: "Hoffmann", gender: "f", birthDate: "1980-05-30", generation: 2, residence: "Kassel", profession: "Architektin", userId: "me", confirmed: true },
  { id: "p-markus", kind: "person", givenName: "Markus", surname: "Weber", gender: "m", birthDate: "1978-09-09", generation: 2, kinship: "dein Ehemann", profession: "Softwareentwickler", userId: "u-markus" },
  { id: "p-thomas", kind: "person", givenName: "Thomas", surname: "Hoffmann", gender: "m", birthDate: "1983-12-01", generation: 2, kinship: "dein Bruder", residence: "Frankfurt", profession: "Physiotherapeut" },
  { id: "p-anja", kind: "person", givenName: "Anja", surname: "Brandt", gender: "f", birthDate: "1986-07-22", generation: 2, kinship: "deine Cousine", residence: "Göttingen", profession: "Ärztin" },
  { id: "p-lena", kind: "person", givenName: "Lena", surname: "Weber", gender: "f", birthDate: "2008-03-14", generation: 3, kinship: "deine Tochter" },
  { id: "p-finn", kind: "person", givenName: "Finn", surname: "Weber", gender: "m", birthDate: "2011-01-08", generation: 3, kinship: "dein Sohn" },
  { id: "p-bello", kind: "pet", givenName: "Bello", surname: "", gender: "x", species: "Hund", birthDate: "2019-05-01", kinship: "Haustier deines Sohnes" },
];
const relations: R[] = [
  { id: "r1", kind: "parent", aId: "p-helga", bId: "p-monika" }, { id: "r2", kind: "parent", aId: "p-werner", bId: "p-monika" },
  { id: "r3", kind: "parent", aId: "p-helga", bId: "p-bernd" }, { id: "r4", kind: "parent", aId: "p-werner", bId: "p-bernd" },
  { id: "r5", kind: "partner", aId: "p-helga", bId: "p-werner", married: true, status: "current" },
  { id: "r6", kind: "partner", aId: "p-monika", bId: "p-klaus", married: true, status: "current", civilDate: "1978-05-12", churchDate: "1978-05-20" },
  { id: "r7", kind: "partner", aId: "p-bernd", bId: "p-ute", married: true, status: "current", civilDate: "1984-09-01" },
  { id: "r8", kind: "parent", aId: "p-monika", bId: "p-sabine" }, { id: "r9", kind: "parent", aId: "p-klaus", bId: "p-sabine" },
  { id: "r10", kind: "parent", aId: "p-monika", bId: "p-thomas" }, { id: "r11", kind: "parent", aId: "p-klaus", bId: "p-thomas" },
  { id: "r12", kind: "parent", aId: "p-bernd", bId: "p-anja" }, { id: "r13", kind: "parent", aId: "p-ute", bId: "p-anja" },
  { id: "r14", kind: "partner", aId: "p-markus", bId: "p-sabine", married: true, status: "current", civilDate: "2006-06-10", churchDate: "2006-06-17", createdBy: { id: "u-markus", name: "Markus Weber" }, confirmed: false },
  { id: "r15", kind: "parent", aId: "p-sabine", bId: "p-lena" }, { id: "r16", kind: "parent", aId: "p-markus", bId: "p-lena" },
  { id: "r17", kind: "parent", aId: "p-sabine", bId: "p-finn" }, { id: "r18", kind: "parent", aId: "p-markus", bId: "p-finn" },
  { id: "r19", kind: "godparent", aId: "p-ute", bId: "p-sabine" },
  { id: "r20", kind: "owner", aId: "p-finn", bId: "p-bello" },
];

/** Households ("Familie <surname>"; head = whose surname names it). Two "Brandt" households test the name hint. */
const HH = { old: { id: "h-brandt-old", surname: "Brandt" }, hoff: { id: "h-hoffmann", surname: "Hoffmann" }, brandt: { id: "h-brandt", surname: "Brandt" }, weber: { id: "h-weber", surname: "Weber" } };
const householdOf: Record<string, [keyof typeof HH, boolean]> = {
  "p-werner": ["old", true], "p-helga": ["old", false], "p-klaus": ["hoff", true], "p-monika": ["hoff", false], "p-thomas": ["hoff", false],
  "p-bernd": ["brandt", true], "p-ute": ["brandt", false], "p-anja": ["brandt", false],
  "p-markus": ["weber", true], "p-sabine": ["weber", false], "p-lena": ["weber", false], "p-finn": ["weber", false], "p-bello": ["weber", false],
};
const household = (id: string) => { const h = householdOf[id]; return h ? { ...HH[h[0]], head: h[1] } : null; };

export function familyState() {
  return { persons: persons.map((p) => ({ ...p })), relations: relations.map((r) => ({ ...r })), points: 0, seq: 100, confirmed: new Set<string>(),
    notRecorded: new Map<string, string[]>(), // person → aspects marked "nicht erfassen"
    photos: new Set<string>(), // persons with an uploaded photo
    residenceGuess: null as string[] | null, // opt-in: residence guess for Thomas ("Wohnt … auch in …?")
    residenceAnswer: null as { value?: string; reject?: string[] } | null,
    genderTodo: false, // opt-in: "Ist Thomas Hoffmann männlich oder weiblich?"
    coupleSuggestion: false, // opt-in: "Bernd Brandt und Ute Brandt – ein Paar?" on Monika's page
    suggestionAccepted: null as Record<string, unknown> | null,
    genderAnswer: null as { gender?: string; none?: boolean } | null,
    personBody: null as Record<string, unknown> | null, // last POST/PUT /persons body
    // opt-in: today's anniversaries (GET /family/today); null = no events
    today: null as { kind: "birthday" | "wedding" | "death"; persons: { id: string; name: string; photo?: string | null }[]; years?: number; self?: boolean }[] | null,
    skipped: [] as string[], // to-do keys put off with "Später" (oldest first)
    // opt-in "Sind das alle Kinder?": marks per person (null = older backend without completeness)
    completeness: null as Map<string, { childIds: string[]; by: { id: string; name: string } | null }> | null,
    completeTodo: null as string | null, // parent asked about in the to-dos ("complete_children")
    completeConflict: false, // next PUT …/complete answers 409 "changed"
    completeBody: null as Record<string, unknown> | null }; // last PUT …/complete body
}
type State = ReturnType<typeof familyState>;

// like the backend: a nickname shown by default replaces the given name ("Willi Habelt")
const name = (p: P) => [p.showNickname && p.nickname ? p.nickname : p.givenName, p.surname].filter(Boolean).join(" ");
const year = (d?: string | null) => (d ? Number(d.slice(0, 4)) : null);
const row = (s: State, p: P) => ({
  id: p.id, kind: p.kind, displayName: name(p), givenName: p.givenName, surname: p.surname, nickname: p.nickname ?? "", gender: p.gender,
  birthYear: year(p.birthDate), deathYear: year(p.deathDate), deceased: !!p.deathDate, photo: null, species: p.species ?? "",
  kinship: p.kinship ? { label: p.kinship } : null, hasLogin: !!p.userId, confirmed: !!p.confirmed, generation: p.kind === "pet" ? null : p.generation ?? null,
  missing: [!p.birthDate && "birthDate", !p.residence && p.kind === "person" && "residence"].filter(Boolean),
  owners: p.kind === "pet" ? s.relations.filter((r) => r.kind === "owner" && r.bId === p.id).map((r) => ({ id: r.aId, name: name(s.persons.find((x) => x.id === r.aId)!) })) : undefined,
  source: "manual", relationCount: s.relations.filter((r) => r.aId === p.id || r.bId === p.id).length, createdBy: null, excluded: false,
  household: household(p.id),
});
const full = (p: P) => ({
  id: p.id, kind: p.kind, userId: p.userId ?? null, hasLogin: !!p.userId, givenName: p.givenName, middleName: "", surname: p.surname,
  maidenName: p.maidenName ?? "", nickname: p.nickname ?? "", showNickname: !!p.showNickname && !!p.nickname, displayName: name(p), gender: p.gender, residence: p.residence ?? "", birthDate: p.birthDate ?? null,
  deathDate: p.deathDate ?? null, deceased: !!p.deathDate, profession: p.profession ?? "", species: p.species ?? "", photo: null,
  privateFields: [], excluded: false, confirmed: !!p.confirmed, kinship: p.kinship ? { label: p.kinship } : null,
});

const childrenOf = (s: State, id: string) => s.relations.filter((r) => r.kind === "parent" && r.aId === id).map((r) => r.bId);
/** Completeness like the backend: stale iff a current child is missing from the snapshot; minors are implicitly complete. */
function completeness(s: State, id: string) {
  const p = s.persons.find((x) => x.id === id)!;
  const kids = childrenOf(s, id);
  const mark = s.completeness?.get(id);
  const stale = !!mark && kids.some((k) => !mark.childIds.includes(k));
  const implicit = !mark && !!p.birthDate && p.birthDate > "2008-10-28";
  return { complete: (!!mark && !stale) || implicit, stale, implicit, childIds: kids, by: mark?.by ?? null, at: mark ? "2026-10-27T10:00:00Z" : null,
    canUndo: !!mark, canSet: true };
}

function detail(s: State, id: string) {
  const p = s.persons.find((x) => x.id === id);
  if (!p) return null;
  const get = (i: string) => s.persons.find((x) => x.id === i)!;
  const rel = (i: string, label?: string) => { const q = get(i); return { id: q.id, name: name(q), photo: null, label: label ?? q.kinship ?? "", deceased: !!q.deathDate, kind: q.kind }; };
  const parents = s.relations.filter((r) => r.kind === "parent" && r.bId === id).map((r) => r.aId);
  const children = s.relations.filter((r) => r.kind === "parent" && r.aId === id).map((r) => r.bId);
  const partners = s.relations.filter((r) => r.kind === "partner" && (r.aId === id || r.bId === id)).map((r) => (r.aId === id ? r.bId : r.aId));
  const siblings = [...new Set([...s.relations.filter((r) => r.kind === "parent" && parents.includes(r.aId) && r.bId !== id).map((r) => r.bId),
    ...s.relations.filter((r) => r.kind === "sibling" && (r.aId === id || r.bId === id)).map((r) => (r.aId === id ? r.bId : r.aId))])];
  // labels relative to the person (like the backend): Mutter/Vater, Tochter/Sohn, Schwester/Bruder
  const by = (i: string, f: string, m: string, x: string) => { const g = get(i).gender; return g === "f" ? f : g === "m" ? m : x; };
  const pets = s.relations.filter((r) => r.kind === "owner" && r.aId === id).map((r) => r.bId);
  const owners = s.relations.filter((r) => r.kind === "owner" && r.bId === id).map((r) => r.aId);
  const godparents = s.relations.filter((r) => r.kind === "godparent" && r.bId === id).map((r) => r.aId);
  return {
    person: { ...full(p), notRecorded: (s.notRecorded.get(id) ?? []).map((aspect) => ({ aspect, by: { id: "me", name: "Sabine Weber" }, canUndo: true })) },
    relations: s.relations.filter((r) => r.aId === id || r.bId === id).map((r) => {
      const other = get(r.aId === id ? r.bId : r.aId);
      const de = r.kind === "partner" ? (r.married ? "verheiratet mit" : "in einer Beziehung mit")
        : r.kind === "parent" ? (r.aId === id ? "Kind" : other.gender === "f" ? "Mutter" : other.gender === "m" ? "Vater" : "Elternteil")
        : r.kind === "owner" ? (r.aId === id ? "Besitzer:in von" : "Haustier von") : r.kind === "godparent" ? (r.aId === id ? "Pate/Patin von" : "Patenkind von") : "Geschwister von";
      const witnesses = (r.witnesses ?? []).map((w) => { const q = get(w); return { id: q.id, name: name(q), photo: null, gender: q.gender }; });
      return { ...r, witnesses, label: { de, en: de }, other: { id: other.id, name: name(other), photo: null, gender: other.gender, kind: other.kind }, confirmed: r.confirmed !== false || s.confirmed.has(r.id),
        canDelete: true, canEdit: true, canConfirm: r.confirmed === false && !s.confirmed.has(r.id) && (r.aId === "p-sabine" || r.bId === "p-sabine") };
    }),
    relatives: { parents: parents.map((i) => rel(i, by(i, "Mutter", "Vater", "Elternteil"))), partners: partners.map((i) => rel(i)),
      children: children.map((i) => rel(i, by(i, "Tochter", "Sohn", "Kind"))), siblings: siblings.map((i) => rel(i, by(i, "Schwester", "Bruder", "Geschwister"))),
      pets: pets.map((i) => rel(i, get(i).species)), owners: owners.map((i) => rel(i)), godparents: godparents.map((i) => rel(i)) },
    canEdit: true, canDelete: p.id !== "p-sabine", canPhoto: true, canConfirm: true,
    ...(s.completeness ? { completeness: { children: completeness(s, id) } } : {}),
  };
}

function todos(s: State) {
  const items: Record<string, unknown>[] = [];
  s.relations.filter((r) => r.confirmed === false && !s.confirmed.has(r.id)).forEach((r) => items.push({ kind: "unconfirmed_fact", relationId: r.id, text: "Markus Weber hat eingetragen: Markus Weber ist dein Ehemann.", action: "confirm_relation" }));
  const ex = (id: string) => s.persons.some((p) => p.id === id);
  // parents of Markus: ask only for what is missing (like the backend's parentsTodo), respecting "nicht erfassen"
  const nr = s.notRecorded.get("p-markus") ?? [];
  const mp = s.relations.filter((r) => r.kind === "parent" && r.bId === "p-markus").map((r) => s.persons.find((p) => p.id === r.aId)!);
  const base = { personId: "p-markus", personName: "Markus Weber", kinship: "dein Ehemann", points: 50, action: "add_relation" };
  if (!nr.includes("parents") && mp.length === 0) items.push({ ...base, kind: "missing_parents", notRecord: "parents", preset: { kinds: ["mother", "father"], ofPersonId: "p-markus" } });
  else if (mp.length === 1 && mp[0].gender === "f" && !nr.includes("father")) items.push({ ...base, kind: "missing_father", notRecord: "father", preset: { kind: "father", kinds: ["father"], ofPersonId: "p-markus" } });
  else if (mp.length === 1 && mp[0].gender === "m" && !nr.includes("mother")) items.push({ ...base, kind: "missing_mother", notRecord: "mother", preset: { kind: "mother", kinds: ["mother"], ofPersonId: "p-markus" } });
  if (ex("p-anja") && !s.persons.find((p) => p.id === "p-anja")?.birthDate) items.push({ kind: "missing_birthday", personId: "p-anja", personName: "Anja Brandt" });
  if (!s.photos.has("p-thomas")) items.push({ kind: "missing_photo", personId: "p-thomas", personName: "Thomas Hoffmann", kinship: "dein Bruder", action: "upload_photo" });
  if (s.residenceGuess && !s.residenceAnswer) items.push({ kind: "residence_suggestion", personId: "p-thomas", personName: "Thomas Hoffmann", points: 25,
    action: "residence_guess", preset: { places: s.residenceGuess },
    text: s.residenceGuess.length === 1 ? `Wohnt Thomas Hoffmann auch in ${s.residenceGuess[0]}?` : "Wo wohnt Thomas Hoffmann?" });
  if (s.genderTodo && !s.genderAnswer) items.push({ kind: "missing_gender", personId: "p-thomas", personName: "Thomas Hoffmann", points: 25, action: "gender_answer" });
  if (s.completeTodo && s.completeness) {
    const c = completeness(s, s.completeTodo);
    const p = s.persons.find((x) => x.id === s.completeTodo)!;
    const kids = c.childIds.map((k) => s.persons.find((x) => x.id === k)!);
    if (!c.complete) items.push({ kind: "complete_children", action: "confirm_complete", personId: p.id, personName: name(p), points: 25,
      text: c.stale ? `Sind es jetzt alle Kinder von ${name(p)}?` : `Ist es korrekt, dass ${name(p)} außer ${kids.map(name).join(" und ")} keine weiteren Kinder hat – auch nicht aus anderen Beziehungen?`,
      textEn: `Is it correct that ${name(p)} has no other children besides ${kids.map(name).join(" and ")} – not even from other relationships?`,
      preset: { childIds: c.childIds, children: kids.map((k) => ({ id: k.id, name: name(k), photo: null })), viewer: "other", stale: c.stale, childless: kids.length === 0, parentGender: p.gender } });
  }
  items.push({ kind: "invite", personId: "p-thomas", personName: "Thomas Hoffmann", points: 500, action: "invite" });
  // extra persons added by tests (id "p-extra…") without a birthday → one to-do each (fills the rotating pool)
  s.persons.filter((p) => p.id.startsWith("p-extra") && !p.birthDate && !(s.notRecorded.get(p.id) ?? []).includes("birthday")).forEach((p) => items.push({ kind: "missing_birthday", personId: p.id, personName: name(p), notRecord: "birthday" }));
  // like the backend: stable key, pinned "Stimmt das?" on top, skipped ones at the back (oldest skip first)
  const keyed = items.map((x) => ({ ...x, key: `${x.kind}:${x.personId ?? ""}:${x.relationId ?? ""}`, pinned: x.kind === "unconfirmed_fact" || undefined }));
  const rank = (x: { key: string; pinned?: boolean }) => (x.pinned ? -2 : s.skipped.indexOf(x.key)); // -1 = not skipped
  keyed.sort((a, b) => rank(a) - rank(b));
  return { count: keyed.length, items: keyed };
}

// Kinship relative to Anja (GET /family/tree?ref=p-anja – the tree's selection); other references: everyone unrelated.
const anjaRel: Record<string, [string, string, string, number]> = { // id → short DE, short EN, class, steps
  "p-helga": ["Großmutter", "grandmother", "blood", 2], "p-werner": ["Großvater", "grandfather", "blood", 2],
  "p-bernd": ["Vater", "father", "blood", 1], "p-ute": ["Mutter", "mother", "blood", 1], "p-monika": ["Tante", "aunt", "blood", 3],
  "p-klaus": ["angeheirateter Onkel", "uncle by marriage", "affinal", 4], "p-sabine": ["Cousine", "cousin", "blood", 4],
  "p-thomas": ["Cousin", "cousin", "blood", 4], "p-markus": ["Mann der Cousine", "cousin's husband", "affinal", 5],
  "p-lena": ["Cousine 2. Grades", "first cousin once removed", "blood", 5], "p-finn": ["Cousin 2. Grades", "first cousin once removed", "blood", 5],
};

// Tree-only persons (not in the list fixture): the neighbour family Schulz (linked to Sabine only socially, Gisela owns a cat),
// a single friend of Klaus with a budgie and a person without any link (→ "others" group).
const treeExtras = [
  { id: "p-x-peter", name: "Peter Schulz", gender: "m", birthYear: 1979, generation: 0 }, { id: "p-x-gisela", name: "Gisela Schulz", gender: "f", birthYear: 1981, generation: 0 },
  { id: "p-x-jonas", name: "Jonas Schulz", gender: "m", birthYear: 2010, generation: 1 }, { id: "p-x-rolf", name: "Rolf Kegel", gender: "m", birthYear: 1954, generation: null },
  { id: "p-x-erika", name: "Erika Fremd", gender: "f", birthYear: 1990, generation: null },
  { id: "p-x-mieze", name: "Mieze", gender: "x", birthYear: 2020, generation: null, kind: "pet" }, { id: "p-x-hansi", name: "Hansi", gender: "x", birthYear: 2021, generation: null, kind: "pet" },
];
const treeExtraEdges = [
  { kind: "partner", a: "p-x-peter", b: "p-x-gisela", status: "current", married: true }, { kind: "parent", a: "p-x-peter", b: "p-x-jonas" },
  { kind: "parent", a: "p-x-gisela", b: "p-x-jonas" }, { kind: "owner", a: "p-x-gisela", b: "p-x-mieze" }, { kind: "owner", a: "p-x-rolf", b: "p-x-hansi" },
];

function tree(s: State, ref?: string | null) {
  const rel = (id: string) => {
    const r = ref === "p-anja" ? anjaRel[id] : undefined;
    return r ? { label: r[0], labelEn: r[1], short: r[0], shortEn: r[1], class: r[2], steps: r[3] } : null;
  };
  return {
    root: "p-sabine",
    ...(ref ? { ref } : {}),
    nodes: [...s.persons.map((p) => ({ id: p.id, name: name(p), photo: null, gender: p.gender, kind: p.kind, deceased: !!p.deathDate, birthYear: year(p.birthDate),
      deathYear: year(p.deathDate), generation: p.generation ?? 0, kinship: p.kinship ?? null, household: household(p.id), hasLogin: !!p.userId, ...(ref ? { rel: rel(p.id) } : {}) })),
      ...treeExtras.map((x) => ({ kind: "person", photo: null, deceased: false, deathYear: null, kinship: null, ...x, ...(ref ? { rel: null } : {}) }))],
    edges: [...s.relations.filter((r) => r.kind === "parent" || r.kind === "partner" || r.kind === "owner").map((r) => ({ kind: r.kind, a: r.aId, b: r.bId, status: r.status, married: r.married })),
      { kind: "mystery", a: "p-sabine", b: "p-thomas" }, ...treeExtraEdges], // unknown edge kinds must be ignored by the tree
    // social edges: never part of the layout, drawn only for the selected person
    socialEdges: [{ kind: "friend", a: "p-sabine", b: "p-anja" }, { kind: "boss", a: "p-klaus", b: "p-anja" }, { kind: "rival", a: "p-anja", b: "p-thomas" },
      { kind: "neighbor", a: "p-sabine", b: "p-x-peter" }, { kind: "friend", a: "p-x-jonas", b: "p-finn" }, { kind: "friend", a: "p-x-rolf", b: "p-klaus" },
      // godparents (a = godparent, b = godchild) and wedding witnesses (a = witness, b = spouse; one edge per spouse)
      ...s.relations.filter((r) => r.kind === "godparent").map((r) => ({ kind: "godparent", a: r.aId, b: r.bId })),
      ...s.relations.filter((r) => r.kind === "partner" && r.married).flatMap((r) => (r.witnesses ?? []).flatMap((w) => [{ kind: "witness", a: w, b: r.aId }, { kind: "witness", a: w, b: r.bId }]))],
  };
}

const json = (route: Route, body: unknown, status = 200) => route.fulfill({ status, contentType: "application/json", body: JSON.stringify(body) });

/** Installs the mocks: /api/me gets edition + family block, /api/family/** is served from state. */
/** treeExtra: merged into every GET /family/tree response (e.g. { hiddenCount: 12 } for the visibility filter). */
export async function mockFamily(page: Page, s: State, opts: { personId?: string | null; treeExtra?: Record<string, unknown> } = {}) {
  const personId = opts.personId === undefined ? "p-sabine" : opts.personId;
  await page.route("**/api/me", async (route) => {
    const res = await route.fetch();
    const me = await res.json();
    me.tenant.edition = "family";
    me.family = { personId, todos: todos(s).count, canContribute: true };
    me.stats.points += s.points;
    me.profileComplete = true;
    me.chatAvailable = true; // the real tenant is a company tenant (chat only after duels there)
    me.user.displayName = "Sabine Weber"; me.user.givenName = "Sabine"; me.user.surname = "Weber"; me.user.photo = null;
    return json(route, me);
  });
  await page.route("**/api/family/**", async (route) => {
    const req = route.request();
    const url = new URL(req.url());
    const path = url.pathname.replace(/^\/api\/family/, "");
    const m = req.method();
    let body: Record<string, unknown> | null = null;
    try { body = req.postDataJSON?.() ?? null; } catch { /* multipart (photo upload) */ }
    if (m === "GET" && path === "/persons") {
      let list = s.persons;
      if (url.searchParams.get("withoutLogin")) list = list.filter((p) => !p.userId);
      if (url.searchParams.get("kind")) list = list.filter((p) => p.kind === url.searchParams.get("kind"));
      return json(route, { persons: list.map((p) => row(s, p)) });
    }
    if (m === "GET" && path === "/todos") return json(route, todos(s));
    if (m === "GET" && path === "/today") return json(route, { date: new Date().toISOString().slice(0, 10), events: s.today ?? [] });
    if (m === "POST" && path === "/todos/skip") {
      const key = String(body?.key ?? "");
      s.skipped = [...s.skipped.filter((k) => k !== key), key];
      return json(route, { ok: true });
    }
    if (m === "GET" && path === "/options") return json(route, { professions: ["Architektin", "Lehrer", "Ärztin", "Schlosser"], species: ["Hund", "Katze"], residences: ["Kassel", "Göttingen", "Frankfurt"], surnames: ["Brandt", "Hoffmann", "Weber"] });
    if (m === "GET" && path.startsWith("/tree")) return json(route, { ...tree(s, url.searchParams.get("ref")), ...opts.treeExtra });
    let mm = path.match(/^\/persons\/([^/]+)$/);
    if (m === "GET" && mm) { const d = detail(s, mm[1]); return d ? json(route, d) : json(route, { error: "not_found" }, 404); }
    if (m === "PUT" && mm) {
      const p = s.persons.find((x) => x.id === mm![1])!;
      if (String(body?.nickname ?? "").length > 40) return json(route, { error: "invalid_person", fields: ["nickname_too_long"] }, 400);
      s.personBody = body;
      Object.assign(p, body);
      return json(route, { person: full(p) });
    }
    const sg = path.match(/^\/persons\/([^/]+)\/suggestions(\/accept)?$/);
    if (sg && m === "GET") {
      const on = s.coupleSuggestion && !s.suggestionAccepted;
      return json(route, { suggestions: on ? [{ kind: "partner", personId: "p-bernd", otherId: "p-ute", reason: "co_parent", points: 25,
        person: { id: "p-bernd", name: "Bernd Brandt", photo: null }, other: { id: "p-ute", name: "Ute Brandt" } }] : [] });
    }
    if (sg && m === "POST") { s.suggestionAccepted = body; return json(route, { relations: [], points: 25 }, 201); }
    const ga = path.match(/^\/persons\/([^/]+)\/gender-answer$/);
    if (m === "POST" && ga) { s.genderAnswer = body as { gender?: string; none?: boolean }; return json(route, { ok: true, points: 25 }); }
    const rg = path.match(/^\/persons\/([^/]+)\/residence-guess$/);
    if (m === "POST" && rg) {
      s.residenceAnswer = body as { value?: string; reject?: string[] };
      if (s.residenceAnswer.value) s.persons.find((x) => x.id === rg[1])!.residence = s.residenceAnswer.value;
      return json(route, { ok: true, points: 25 });
    }
    const ph = path.match(/^\/persons\/([^/]+)\/photo$/);
    if (m === "PUT" && ph) { s.photos.add(ph[1]); return json(route, { person: full(s.persons.find((x) => x.id === ph[1])!) }); }
    if (m === "POST" && path === "/persons") {
      const b = body as { kind: "person" | "pet"; givenName: string; surname: string; gender: G; species?: string; nickname?: string; showNickname?: boolean; birthDate?: string | null; deathDate?: string | null; relation?: { kind: string; otherId: string } };
      if (b.deathDate && b.deathDate > new Date().toISOString().slice(0, 10)) return json(route, { error: "invalid_person", fields: ["death_in_future"] }, 400);
      if ((b.nickname ?? "").length > 40) return json(route, { error: "invalid_person", fields: ["nickname_too_long"] }, 400);
      if (!b.relation) return json(route, { error: "relation_required" }, 409);
      s.personBody = body;
      if (b.kind === "pet" && b.relation.kind !== "pet") return json(route, { error: "invalid_kind" }, 409);
      const id = `p-new${s.seq++}`;
      s.persons.push({ id, kind: b.kind, givenName: b.givenName, surname: b.surname, nickname: b.nickname, showNickname: b.showNickname, gender: b.gender, species: b.species, birthDate: b.birthDate, deathDate: b.deathDate, generation: 1, kinship: "neu" });
      const k = b.relation.kind;
      const r: R = k === "mother" || k === "father" || k === "parent" ? { id: `r${s.seq++}`, kind: "parent", aId: id, bId: b.relation.otherId }
        : k === "pet" ? { id: `r${s.seq++}`, kind: "owner", aId: b.relation.otherId, bId: id }
        : k === "child" || k === "daughter" || k === "son" ? { id: `r${s.seq++}`, kind: "parent", aId: b.relation.otherId, bId: id }
        : k === "sister" || k === "brother" || k === "sibling" ? { id: `r${s.seq++}`, kind: "sibling", aId: id, bId: b.relation.otherId }
        : k === "godmother" || k === "godfather" ? { id: `r${s.seq++}`, kind: "godparent", aId: id, bId: b.relation.otherId }
        : k === "godchild" ? { id: `r${s.seq++}`, kind: "godparent", aId: b.relation.otherId, bId: id }
        : { id: `r${s.seq++}`, kind: "partner", aId: id, bId: b.relation.otherId, married: true, status: "current" };
      s.relations.push(r);
      s.points += 150;
      return json(route, { person: full(s.persons.at(-1)!), relation: r, points: 150 });
    }
    if (m === "POST" && path === "/relations") {
      const b = body as { kind: string; personId: string; otherId: string };
      const r: R = b.kind === "mother" || b.kind === "father" ? { id: `r${s.seq++}`, kind: "parent", aId: b.personId, bId: b.otherId }
        : b.kind === "owner" ? { id: `r${s.seq++}`, kind: "owner", aId: b.personId, bId: b.otherId }
        : b.kind === "pet" ? { id: `r${s.seq++}`, kind: "owner", aId: b.otherId, bId: b.personId }
        : b.kind === "child" ? { id: `r${s.seq++}`, kind: "parent", aId: b.otherId, bId: b.personId }
        : b.kind === "sister" || b.kind === "brother" ? { id: `r${s.seq++}`, kind: "sibling", aId: b.personId, bId: b.otherId }
        : b.kind === "godmother" || b.kind === "godfather" ? { id: `r${s.seq++}`, kind: "godparent", aId: b.personId, bId: b.otherId }
        : { id: `r${s.seq++}`, kind: "partner", aId: b.personId, bId: b.otherId, married: true, status: b.kind === "wasMarried" || b.kind === "wasPartner" ? "former" : "current" };
      if (s.relations.some((x) => x.kind === r.kind && x.aId === r.aId && x.bId === r.bId)) return json(route, { error: "relation_exists" }, 409);
      s.relations.push(r);
      s.points += 50;
      return json(route, { relation: r, points: 50 });
    }
    mm = path.match(/^\/persons\/([^/]+)\/not-recorded(?:\/([^/]+))?$/);
    if (mm && (m === "POST" || m === "DELETE")) {
      const list = s.notRecorded.get(mm[1]) ?? [];
      const aspect = m === "POST" ? String(body?.aspect) : mm[2];
      s.notRecorded.set(mm[1], m === "POST" ? [...new Set([...list, aspect])] : list.filter((a) => a !== aspect));
      return json(route, { notRecorded: s.notRecorded.get(mm[1])!.map((a) => ({ aspect: a, canUndo: true })) });
    }
    mm = path.match(/^\/persons\/([^/]+)\/complete$/);
    if (mm && s.completeness && (m === "PUT" || m === "DELETE")) {
      if (m === "DELETE") { s.completeness.delete(mm[1]); return route.fulfill({ status: 204 }); }
      s.completeBody = body;
      const ids = (body?.childIds as string[] | undefined) ?? [];
      const kids = childrenOf(s, mm[1]);
      if (s.completeConflict || kids.some((k) => !ids.includes(k))) { s.completeConflict = false; return json(route, { error: "changed" }, 409); }
      s.completeness.set(mm[1], { childIds: ids, by: { id: "me", name: "Sabine Weber" } });
      s.points += 25;
      return json(route, { points: 25 });
    }
    mm = path.match(/^\/relations\/([^/]+)$/);
    if (m === "PUT" && mm) { // edit relation: married/status/wedding dates/half (future dates → 400 like the backend)
      const r = s.relations.find((x) => x.id === mm![1]);
      if (!r) return json(route, { error: "not_found" }, 404);
      const b = (body ?? {}) as Partial<R> & { half?: boolean; kind?: string; personId?: string; otherId?: string };
      if (b.witnesses && b.witnesses.length > 4) return json(route, { error: "too_many_witnesses" }, 400);
      if (b.witnesses?.some((w) => w === r.aId || w === r.bId)) return json(route, { error: "invalid_witness" }, 400);
      if (b.kind) { // type change (partner kinds only in these tests)
        const k = b.kind;
        delete b.kind; delete b.personId; delete b.otherId;
        const married = k === "married" || k === "was_married";
        Object.assign(r, { kind: "partner", married, status: k.startsWith("was_") ? "former" : "current",
          ...(married ? {} : { civilDate: null, churchDate: null }) });
      }
      const today = new Date().toISOString().slice(0, 10);
      if ([b.civilDate, b.churchDate].some((d) => d && d > today)) return json(route, { error: "invalid_date" }, 400);
      Object.assign(r, b);
      if (r.civilDate === "") r.civilDate = null; // like the backend: "" clears a date, null/absent = unchanged
      if (r.churchDate === "") r.churchDate = null;
      if (r.civilDate || r.churchDate) r.married = true;
      return json(route, { relation: r });
    }
    mm = path.match(/^\/relations\/([^/]+)\/(confirm|dispute)$/);
    if (m === "POST" && mm) { s.confirmed.add(mm[1]); return json(route, { ok: true }); }
    mm = path.match(/^\/persons\/([^/]+)\/(claim|confirm)$/);
    if (m === "POST" && mm) return json(route, { ok: true });
    return json(route, { error: "not_mocked" }, 404);
  });
}
