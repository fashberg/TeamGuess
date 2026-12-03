"use client";
// Result of a played question as a bottom sheet: slides up over the (dimmed) question, the revealed person's
// photo overlaps the top edge with a colored ring, the fact the question asked about is highlighted as a pill.
import { useEffect, useRef, useState } from "react";
import Link from "next/link";
import { formatPartialDate } from "@/lib/partialDate";
import { useLocale, useTranslations } from "next-intl";
import { Alert, Box, Button, Chip, Paper, Slide, Stack, Typography } from "@mui/material";
import { keyframes } from "@mui/material/styles";
import ArrowForwardRoundedIcon from "@mui/icons-material/ArrowForwardRounded";
import HomeRoundedIcon from "@mui/icons-material/HomeRounded";
import BoltRoundedIcon from "@mui/icons-material/BoltRounded";
import CheckCircleRoundedIcon from "@mui/icons-material/CheckCircleRounded";
import LocalFireDepartmentRoundedIcon from "@mui/icons-material/LocalFireDepartmentRounded";
import WorkRoundedIcon from "@mui/icons-material/WorkRounded";
import ApartmentRoundedIcon from "@mui/icons-material/ApartmentRounded";
import EventRoundedIcon from "@mui/icons-material/EventRounded";
import SupervisorAccountRoundedIcon from "@mui/icons-material/SupervisorAccountRounded";
import type { AnswerResult, Reveal } from "@/lib/types";
import { PeekImg } from "@/components/PhotoPeek";
import PersonAvatar from "./PersonAvatar";
import NewbieChip from "./NewbieChip";
import CodeChip from "./CodeChip";
import DepartmentLinks, { departmentList } from "./DepartmentLinks";
import { PersonFacts, formatSince, type PersonFact } from "./BusinessCard";
import { gradientText } from "@/theme";
import ReportQuestionButton from "./ReportQuestionDialog";
import { useEdition } from "@/lib/useEdition";
import { mediaUrl } from "@/lib/hooks";
import { revealHlSx as hlSx } from "./revealStyles";
import FamilyRevealFacts, { familyExplain } from "./family/FamilyRevealFacts";

// Reveal colors: fixed dark green/red so white text stays readable in every theme/skin
// (some dark palettes use a very light success/error color)
export const REVEAL_CORRECT = "#15803d";
export const REVEAL_WRONG = "#be123c";

const PHOTO = 144;         // photo diameter
const PHOTO_OVERLAP = 72;  // how far the photo sticks out above the sheet
const pop = keyframes`0%{transform:scale(.6);opacity:0}60%{transform:scale(1.15);opacity:1}100%{transform:scale(1)}`;

type Highlight = "department" | "title" | "since" | "name" | "code" | "manager" | null;
const DEPT_TEMPLATES = ["name_department", "photo_department", "dept_member", "dept_code"];
const NAME_TEMPLATES = ["photo_who", "name_photo", "similar_name_photo", "name_spelling", "surname_spelling"];
const CODE_TEMPLATES = ["photo_code", "code_photo"];

/** Family persons a question is about (subject, answer person, a short proof list such as both persons of an age gap
 *  question) – the report dialog offers to correct each of them. */
function involvedPersons(r: Reveal): { id: string; name: string }[] {
  const out: { id: string; name: string }[] = [];
  const add = (id?: string, name?: string) => { if (id && name && !out.some((x) => x.id === id)) out.push({ id, name }); };
  add(r.subjectId, r.subjectName);
  add(r.personId, r.name);
  if ((r.people?.length ?? 0) <= 2) r.people?.forEach((p) => add(p.id, p.name));
  return out.slice(0, 3);
}

/** Asked fact by template – fallback for instances created before the API sent Reveal.highlight. */
function templateHighlight(template: string | undefined): string | undefined {
  if (!template) return undefined;
  if (DEPT_TEMPLATES.includes(template)) return "department";
  if (template === "name_title") return "title";
  if (template === "years_at_company") return "since";
  if (CODE_TEMPLATES.includes(template)) return "code";
  if (NAME_TEMPLATES.includes(template)) return "name";
  return undefined;
}

/** Which business-card fact of the revealed person the question asked about (null = nothing special, show all
 *  facts). Family fact lines (relation, residence, …) are highlighted by FamilyRevealFacts. */
export function revealHighlight(template: string | undefined, person: Reveal): Highlight {
  switch (person.highlight || templateHighlight(template)) {
    case "department": return departmentList(person.departments, person.department).length ? "department" : null;
    case "title": return person.title ? "title" : null;
    case "since": return person.since ? "since" : null;
    case "code": return person.code ? "code" : "name";
    case "name": return "name";
    case "manager": return person.manager ? "manager" : "name"; // "Who is X's manager?": card of X, manager = answer
    default: return null;
  }
}

/** Full years between a YYYY-MM month and today. */
const yearsSince = (since: string) => {
  const [y, m] = since.split("-").map(Number);
  const now = new Date();
  return Math.max(0, Math.floor(((now.getFullYear() - y) * 12 + (now.getMonth() + 1 - m)) / 12));
};

export default function RevealSheet({ result, template, isQotd, canMessage, onNext, instanceId, correctLabel, correctImage, primaryAction, kids }: {
  result: AnswerResult; template?: string; isQotd: boolean; canMessage: boolean; onNext: () => void;
  /** kids mode: never show deductions (slow answers, wrong answers, first-penalty hint) – the server sends none anyway */
  kids?: boolean;
  /** replaces the "next question" button (e.g. the 1:1 duel offer); a small "keep playing" button then calls onNext */
  primaryAction?: React.ReactNode;
  /** Text of the correct option – shown when the card doesn't show the answer (free-text/place/number answers). */
  correctLabel?: string;
  /** Image of the correct option (image answers of company questions). */
  correctImage?: string;
  /** Played question instance: enables "report question". */
  instanceId?: string;
}) {
  const t = useTranslations("play");
  const tc = useTranslations("card");
  const locale = useLocale();
  const person = result.reveal?.name && !result.skipped ? result.reveal : null;
  // Family tenants: subjects are persons (links to /family/{personId}), family facts instead of the business card
  const family = useEdition() === "family";
  const personHref = (r: Reveal) => (family ? (r.personId ? `/family/${r.personId}` : undefined) : r.userId ? `/people/${r.userId}` : undefined);
  const href = person ? personHref(person) : undefined;
  const hl = person ? revealHighlight(template, person) : null;
  const ageGap = template === "fam_age_gap" && !!result.reveal?.people?.some((p) => p.birthDate);
  const longDate = (d: string) => formatPartialDate(d, locale, "long") ?? d; // full, "14. März" or "1982"
  // Does the card itself show the asked fact? (business-card pill/name, family fact line, count proof list)
  const cardShowsAnswer = !!person && (hl !== null || (family && !!person.highlight) || correctLabel === person.name);
  // Wrong or timed out: name the correct answer when no card shows it. Skipping never reveals the answer.
  const showCorrect = !result.correct && !result.skipped && !cardShowsAnswer && (!!correctLabel || !!correctImage);
  // One sentence about the wrongly chosen person, matching what the question asked
  const chosenSentence = (c: Reveal) => {
    const name = <strong>{c.name}</strong>;
    if (family) return familyExplain(c, locale);
    const depts = departmentList(c.departments, c.department).join(", ");
    // code questions ("Who has the code CSE?"): the chosen person's own code
    if (template && (CODE_TEMPLATES.includes(template) || template === "dept_code") && c.code) {
      return template === "dept_code" && depts
        ? t.rich("chosenCodeWorks", { name: () => name, code: c.code, dept: depts })
        : t.rich("chosenCode", { name: () => name, code: c.code });
    }
    if (template === "reports_to" && c.manager) return t.rich("chosenReports", { name: () => name, manager: c.manager });
    if (template === "manager_of") { // who this person actually leads, otherwise their role
      if (c.reports?.length) {
        const more = (c.reportsCount ?? c.reports.length) - c.reports.length;
        return t.rich("chosenLeads", { name: () => name, people: new Intl.ListFormat(locale, { type: "conjunction" }).format(c.reports), more });
      }
      if (c.title && depts) return t.rich("chosenRole", { name: () => name, title: c.title, dept: depts });
    }
    // "Who is this?" / "Which photo is …?": the picked person is someone else
    if (template && NAME_TEMPLATES.includes(template)) {
      return depts ? t.rich("chosenIsFrom", { name: () => name, dept: depts }) : t.rich("chosenIs", { name: () => name });
    }
    if (depts) return t.rich("chosenWorks", { name: () => name, dept: depts });
    if (c.title) return t.rich("chosenTitleOnly", { name: () => name, title: c.title });
    return name;
  };
  const ring = result.skipped ? "var(--mui-palette-divider)" : result.correct ? REVEAL_CORRECT : REVEAL_WRONG;
  const verdictColor = result.correct ? REVEAL_CORRECT : result.skipped ? "text.secondary" : REVEAL_WRONG;
  const verdict = result.correct ? t("correct") : result.skipped ? t("skipped") : result.timedOut ? t("timedOut") : t("wrong");

  // The sheet is fixed at the bottom: a spacer of the same height keeps the page content scrollable above it
  const sheetRef = useRef<HTMLDivElement | null>(null);
  const [height, setHeight] = useState(0);
  useEffect(() => {
    const el = sheetRef.current;
    if (!el) return;
    const ro = new ResizeObserver(() => setHeight(el.offsetHeight));
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  // manager questions: X's team is shown as a pill next to the manager → not repeated in the facts
  const omit: PersonFact[] = hl === "department" || hl === "title" || hl === "since" ? [hl] : hl === "manager" ? ["department"] : [];
  const depts = person ? departmentList(person.departments, person.department) : [];
  const pill = person && hl && (hl === "department" || hl === "title" || hl === "since") ? (
    <Stack direction="row" spacing={1} data-testid="reveal-highlight" data-highlight={hl}
      sx={[{ alignSelf: "center", alignItems: "center", maxWidth: "100%", px: 1.75, py: 1, borderRadius: 999, fontWeight: 800 }, ...(hlSx as object[])]}>
      {hl === "department" ? <ApartmentRoundedIcon fontSize="small" /> : hl === "title" ? <WorkRoundedIcon fontSize="small" /> : <EventRoundedIcon fontSize="small" />}
      <Typography sx={{ fontWeight: 800, lineHeight: 1.25, minWidth: 0, overflowWrap: "anywhere" }}>
        {hl === "department" ? <DepartmentLinks departments={depts} testId="card-dept-link" />
          : hl === "title" ? person.title
          : t("revealSince", { date: formatSince(person.since, locale) ?? "", years: yearsSince(person.since!) })}
      </Typography>
    </Stack>
  ) : person && hl === "manager" ? (
    // manager questions: the card shows the person asked about with their team, the manager (the answer) highlighted
    <Stack spacing={1} sx={{ alignItems: "center" }}>
    {depts.length > 0 && (
      <Stack direction="row" spacing={1} data-testid="reveal-team"
        sx={{ alignItems: "center", maxWidth: "100%", px: 1.75, py: 0.75, borderRadius: 1, border: 2, borderColor: "divider" }}>
        <ApartmentRoundedIcon fontSize="small" color="action" />
        <Typography sx={{ fontWeight: 800, fontSize: "1.1rem", lineHeight: 1.25, minWidth: 0, overflowWrap: "anywhere" }}>
          <DepartmentLinks departments={depts} testId="card-dept-link" />
        </Typography>
      </Stack>
    )}
    <Stack direction="row" spacing={1} data-testid="reveal-highlight" data-highlight="manager"
      sx={[{ alignSelf: "center", alignItems: "center", maxWidth: "100%", pl: 0.75, pr: 1.75, py: 0.75, borderRadius: 999, fontWeight: 800 }, ...(hlSx as object[])]}>
      {person.managerImage ? <PersonAvatar name={person.manager!} photo={person.managerImage} size={36} zoom />
        : <SupervisorAccountRoundedIcon fontSize="small" sx={{ ml: 0.5 }} />}
      <Typography sx={{ fontWeight: 800, lineHeight: 1.25, minWidth: 0, overflowWrap: "anywhere" }}>
        {t.rich("revealManager", { name: () => person.managerId && !family
          ? <Box component={Link} href={`/people/${person.managerId}`} sx={{ color: "inherit" }} data-testid="reveal-manager-link">{person.manager}</Box>
          : <>{person.manager}</> })}
      </Typography>
    </Stack>
    </Stack>
  ) : null;

  return (
    <>
      <Box aria-hidden sx={{ height: Math.max(0, height - 8) }} />
      {/* Fixed, centering frame: phones = bottom sheet; tablet/desktop = floating card, centered and a bit higher */}
      <Box sx={{ position: "fixed", left: 0, right: 0, bottom: { xs: 0, sm: "6vh" }, zIndex: 1200, display: "flex", justifyContent: "center",
        px: { xs: 0, sm: 2 }, pointerEvents: "none" }}>
      <Slide in direction="up" appear>
        <Paper ref={sheetRef} elevation={0} data-testid="result" data-swipe-zone
          sx={{ position: "relative", pointerEvents: "auto", width: "100%", maxWidth: { sm: 600 },
            borderRadius: { xs: "26px 26px 0 0", sm: "26px" }, backgroundImage: "none", boxShadow: "0 -8px 30px rgba(0,0,0,.25)",
            display: "flex", flexDirection: "column", maxHeight: { xs: "78dvh", sm: "70dvh" }, overflow: "visible",
            pt: person ? `${PHOTO_OVERLAP + 8}px` : 3, pb: "env(safe-area-inset-bottom)" }}>
          {/* Drag grip (decorative: swipe left = next, up = message) */}
          <Box sx={{ position: "absolute", top: 8, left: "50%", width: 40, height: 4, borderRadius: 4, bgcolor: "divider", transform: "translateX(-50%)" }} />
          {person && (
            // Photo → view large; without a photo the avatar links to the profile (like the name)
            <Box component={href && !person.image ? Link : "div"} href={href && !person.image ? href : undefined}
              sx={{ position: "absolute", top: -PHOTO_OVERLAP, left: "50%", transform: "translateX(-50%)", borderRadius: "50%", textDecoration: "none" }}>
              <PersonAvatar name={person.name} photo={person.image} code={person.code} size={PHOTO} zoom data-testid="reveal-photo"
                sx={{ border: "5px solid", borderColor: "background.paper", boxShadow: `0 0 0 4px ${ring}` }} />
            </Box>
          )}

          <Box data-swipe-scroll sx={{ overflowY: "auto", minHeight: 0, flex: "1 1 auto", px: 2, pb: 1 }}>
            <Stack spacing={1.25}>
              <Box sx={{ textAlign: "center" }}>
                <Stack direction="row" spacing={1} sx={{ justifyContent: "center", alignItems: "baseline", flexWrap: "wrap" }}>
                  <Typography variant="h6" sx={{ fontWeight: 800, color: verdictColor, lineHeight: 1.3 }}>
                    {result.correct ? "✓ " : result.skipped ? "" : "✗ "}{verdict}
                  </Typography>
                  {result.points > 0 && (
                    <Typography variant="h6" sx={{ fontWeight: 800, lineHeight: 1.3, display: "inline-block", animation: `${pop} .5s`, ...gradientText }}>
                      {t("points", { points: result.points })}
                    </Typography>
                  )}
                  {result.points > 0 && result.pointsFactor && result.pointsFactor !== 1 && (
                    <Typography variant="caption" color="text.secondary" sx={{ fontWeight: 700 }} data-testid="reveal-points-factor">
                      {t("pointsFactor", { factor: result.pointsFactor.toLocaleString(locale, { maximumFractionDigits: 1 }) })}
                    </Typography>
                  )}
                </Stack>
              </Box>

              {/* The card doesn't show the answer (free text, places, numbers, images …): name it in the sheet itself */}
              {showCorrect && (
                <Stack data-testid="reveal-correct-answer" spacing={0.75}
                  sx={{ alignItems: "center", textAlign: "center", p: 1.25, borderRadius: "12px", border: 2, borderColor: REVEAL_CORRECT }}>
                  <Typography variant="caption" color="text.secondary" component="div">{t("correctAnswerWas")}</Typography>
                  {correctImage && (
                    <PeekImg src={mediaUrl(correctImage) ?? ""} alt={correctLabel ?? ""} testId="reveal-correct-image"
                      sx={{ width: 96, height: 96, objectFit: "cover", borderRadius: "10px", display: "block" }} />
                  )}
                  {correctLabel && <Typography sx={{ fontWeight: 800, fontSize: "1.15rem", color: REVEAL_CORRECT, overflowWrap: "anywhere" }}>{correctLabel}</Typography>}
                </Stack>
              )}

              {/* Wrong answer naming a person: who you picked ("Peter works in …") */}
              {result.chosen && !result.correct && (
                <Stack direction="row" spacing={1.25} data-testid="reveal-chosen"
                  sx={{ alignItems: "center", p: 1.25, borderRadius: "12px", border: 1, borderColor: REVEAL_WRONG, bgcolor: "action.hover" }}>
                  <PersonAvatar name={result.chosen.name} photo={result.chosen.image} code={result.chosen.code} size={48} zoom />
                  <Box sx={{ minWidth: 0 }}>
                    <Typography variant="caption" color="text.secondary" component="div">{t("chosenTitle")}</Typography>
                    <Typography sx={{ fontSize: "1.05rem", lineHeight: 1.3 }}>{chosenSentence(result.chosen)}</Typography>
                  </Box>
                </Stack>
              )}
              {person && !result.correct && !showCorrect && hl !== "manager" && <Typography variant="caption" color="text.secondary" sx={{ textAlign: "center" }}>{tc("rightAnswer")}</Typography>}

              {person && (
                <Stack spacing={1.25} data-testid="business-card">
                  <Stack spacing={0.5} sx={{ alignItems: "center", textAlign: "center" }}>
                    {person.newbie && <NewbieChip />}
                    <Typography variant="h5" sx={{ fontWeight: 800, lineHeight: 1.2, textDecoration: "none", color: "inherit", overflowWrap: "anywhere",
                      fontSize: hl === "name" ? "1.75rem" : "1.4rem", // Name is the answer: yellow marker stroke behind it
                      ...(hl === "name" ? { px: 0.75, backgroundImage: "linear-gradient(transparent 60%, rgba(245,197,24,.55) 60%)" } : {}) }}
                      {...(href ? { component: Link, href, "data-testid": "card-profile-link" } : {})}>
                      {person.name}
                    </Typography>
                    {hl === "code" ? (
                      <Box data-testid="code-chip" data-highlight="code"
                        sx={[{ px: 1.75, py: 0.5, borderRadius: 999, fontWeight: 800, fontSize: "1.1rem", letterSpacing: 1,
                          fontFamily: "ui-monospace, SFMono-Regular, Menlo, monospace" }, ...(hlSx as object[])]}>
                        {person.code}
                      </Box>
                    ) : <CodeChip code={person.code} />}
                  </Stack>
                  {pill}
                  {family ? <FamilyRevealFacts person={person} /> : <PersonFacts person={person} omit={omit} sx={{ px: 0.5 }} large />}
                </Stack>
              )}

              {((!!result.speedBonus && (!kids || result.speedBonus > 0)) || (!!result.penalty && !kids) || result.combo > 1 || result.dailyBonus > 0 || result.qotdBonus > 0) && (
                <Stack direction="row" spacing={1} sx={{ flexWrap: "wrap", rowGap: 1, justifyContent: "center" }}>
                  {!!result.speedBonus && result.speedBonus > 0 && <Chip size="small" color="primary" icon={<BoltRoundedIcon />}
                    label={t("speedBonus", { points: result.speedBonus })} data-testid="speed-bonus" />}
                  {!kids && !!result.speedBonus && result.speedBonus < 0 && <Chip size="small" variant="outlined"
                    label={t("slowDeduction", { points: -result.speedBonus })} data-testid="slow-deduction" />}
                  {!kids && !!result.penalty && result.penalty > 0 && <Chip size="small" color="error" variant="outlined"
                    label={t("penalty", { points: result.penalty })} data-testid="penalty" />}
                  {result.combo > 1 && <Chip size="small" color="warning" label={t("combo", { combo: result.combo })} />}
                  {result.dailyBonus > 0 && <Chip size="small" color="warning" icon={<LocalFireDepartmentRoundedIcon />}
                    label={t("dailyBonus", { points: result.dailyBonus })} data-testid="daily-bonus" />}
                  {result.qotdBonus > 0 && <Chip size="small" color="secondary" label={t("qotdBonus", { points: result.qotdBonus })} />}
                </Stack>
              )}
              {!kids && result.firstPenalty && <Alert severity="info" data-testid="first-penalty">{t("firstPenalty")}</Alert>}
              {!result.skipped && result.reveal?.facts && result.reveal.facts.length > 0 && (
                <Box data-testid="reveal-facts">
                  <Typography variant="caption" color="text.secondary">{result.reveal.factsBy === "department" ? t("revealFactsDept") : t("revealFacts")}</Typography>
                  {result.reveal.facts.map((f) => (
                    <Stack key={f.label} direction="row" spacing={1} sx={{ alignItems: "center", py: 0.25,
                      color: f.correct ? "success.main" : "text.secondary", fontWeight: f.correct ? 700 : 400 }}>
                      {f.correct ? <CheckCircleRoundedIcon sx={{ fontSize: 16 }} /> : <Box sx={{ width: 16 }} />}
                      <Typography sx={{ flex: 1, minWidth: 0, fontWeight: "inherit", fontSize: "1.05rem" }} noWrap>{f.label}</Typography>
                      <Typography sx={{ fontWeight: 800, fontSize: "1.15rem", fontVariantNumeric: "tabular-nums" }}>{f.count}</Typography>
                    </Stack>
                  ))}
                </Box>
              )}
              {/* Proof for count questions: everyone who was counted */}
              {!result.skipped && result.reveal?.people && result.reveal.people.length > 0 && (
                <Box data-testid="reveal-proof">
                  <Typography variant="caption" color="text.secondary">{ageGap ? t("revealProofBirthDates") : t("revealProof", { count: result.reveal.people.length })}</Typography>
                  <Stack spacing={0.5} sx={{ mt: 0.5 }}>
                    {result.reveal.people.map((p, i) => (
                      <Stack key={p.id} direction="row" spacing={1.25} component={Link} href={family ? `/family/${p.id}` : `/people/${p.id}`}
                        sx={{ alignItems: "center", color: "inherit", textDecoration: "none", py: 0.25 }}>
                        <Typography sx={{ width: 22, textAlign: "right", color: "text.secondary", fontVariantNumeric: "tabular-nums", fontSize: "0.85rem" }}>{i + 1}</Typography>
                        <PersonAvatar name={p.name} photo={p.image} size={36} />
                        <Box sx={{ minWidth: 0 }}>
                          <Typography sx={{ fontWeight: 600, fontSize: "1.05rem", lineHeight: 1.2 }} noWrap>{p.name}</Typography>
                          {(() => { const kin = family ? (locale === "en" ? p.kinshipEn || p.kinship : p.kinship) || p.department : p.department;
                            const sub = [p.birthDate ? longDate(p.birthDate) : "", kin].filter(Boolean).join(" · ");
                            return sub ? <Typography variant="caption" color="text.secondary" noWrap component="div">{sub}</Typography> : null; })()}
                        </Box>
                      </Stack>
                    ))}
                  </Stack>
                  {/* age gap: the answer itself below both birth dates */}
                  {ageGap && correctLabel && (
                    <Typography sx={{ mt: 1, fontWeight: 700 }} data-testid="reveal-age-gap">{t("revealAgeGap", { gap: correctLabel })}</Typography>
                  )}
                </Box>
              )}
            </Stack>
          </Box>

          {/* Footer outside the scroll area: the (auto-focused) button never scrolls the photo out of view */}
          <Box sx={{ px: 2, pt: 1, pb: 1.5 }}>
            {primaryAction ? (<>
              {primaryAction}
              <Button onClick={onNext} size="small" fullWidth endIcon={<ArrowForwardRoundedIcon />} sx={{ mt: 0.75 }} data-testid="next">
                {t("keepPlaying")}
              </Button>
            </>) : (
            <Button onClick={onNext} variant="contained" size="large" fullWidth
              startIcon={isQotd ? <HomeRoundedIcon /> : undefined} endIcon={isQotd ? undefined : <ArrowForwardRoundedIcon />}
              autoFocus data-testid="next">
              {isQotd ? t("backHome") : t("next")}
            </Button>
            )}
            <Stack direction="row" sx={{ justifyContent: "center", alignItems: "center", flexWrap: "wrap", columnGap: 1, mt: 1.5 }}>
              <Typography variant="caption" color="text.secondary" data-testid="swipe-hint"
                sx={{ textAlign: "center", fontSize: "0.72rem", "@media (pointer: fine)": { display: "none" } }}>
                {t("swipeNext")}{canMessage && ` · ${t("swipeMessage")}`}
              </Typography>
              {instanceId && <ReportQuestionButton key={instanceId} instanceId={instanceId} template={template}
                familyPerson={!family || !person ? null : person.subjectId ? { id: person.subjectId, name: person.subjectName ?? "" }
                  : person.personId ? { id: person.personId, name: person.name ?? "" } : null}
                involved={family && person ? involvedPersons(person) : undefined} />}
              {/* leave the game (the question of the day already goes home with the main button) */}
              {!isQotd && (
                <Button component={Link} href="/" size="small" variant="outlined" color="primary" startIcon={<HomeRoundedIcon sx={{ fontSize: "0.95rem !important" }} />}
                  data-testid="end-game" sx={{ fontSize: "0.72rem", fontWeight: 700, textTransform: "none", minHeight: 0, py: 0.25, px: 1.25,
                    borderRadius: 99, "& .MuiButton-startIcon": { mr: 0.5 } }}>
                  {t("endGame")}
                </Button>
              )}
            </Stack>
          </Box>
        </Paper>
      </Slide>
      </Box>
    </>
  );
}
