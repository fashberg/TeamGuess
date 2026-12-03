import { expect, test } from "@playwright/test";
import de from "../messages/de.json";
import en from "../messages/en.json";

// Family edition wording (no browser needed): merges familyOverrides over the messages like EditionMessages does
// and fails if a string a family tenant can see still talks about colleagues, departments, the company, the team …
// A key that is only shown in company tenants (hidden in family, SSO-only, pre-login without an edition …) goes
// into COMPANY_ONLY with a reason – everything else needs a family override (familyOverrides) or neutral wording.

type Tree = { [k: string]: unknown };

const FORBIDDEN = /team(?!guess)|kolleg|abteilung|(?<!con)firm(?:a|en)|unternehmen|mitarbeit|company|compan(?:y|ies)|colleague|department|employee|workplace|office|büro/i;

/** The relation kinds listed in the family help texts (intentional). */
const ALLOWED_PHRASES = ["Freund:innen, Kolleg:innen, Nachbar:innen und Chef:innen", "Nachbar:innen, Kolleg:innen und Chef:innen",
  "Friends, colleagues, neighbors and bosses", "neighbors, colleagues and bosses"];

/** Key prefixes (dot paths) that cannot be reached in family tenants, or are intentional there. */
const COMPANY_ONLY: string[] = [
  "landing.", // public product landing page (base domain), not a family host
  "family.rel.", "family.relOf.", "family.relKind.", "family.groups.", "family.who.youAre.", "family.audit.roles.", // social relation kinds colleague/boss/employee (intentional)
  "admin.templates.fam_", // admin names of those relation templates (intentional)
  "admin.edition.", "admin.plan.editions.", "errors.edition_required", "admin.transfer.errors.edition_mismatch", // edition picker (super admin)
  "admin.templates.", "admin.conditions.", // company templates; the family tenant's autogen list only shows family templates
  "admin.authModeHint.", "admin.tenantStatusHint.active", "admin.emailDomainsHint", "admin.shortcodes", "admin.departmentSeparator", // hidden for family tenants
  "admin.demoDataConfirm", // family tenants use admin.demoDataConfirmFamily
  "sso.", "employees.", "userData.", "smtp.", "specials.", // SSO wizard, user data table, platform SMTP, special questions: not in family
  "xlsxImport.codes.", "xlsxImport.manualText", // company import file codes; the family import has its own codes
  "profileEdit.", "profile.editHint", "profile.department", "profile.departments", "profile.since", "card.since", "card.newbieHint", // directory profile (family: family person card; newbie needs a hire date)
  "profile.learning.facets.department", "create.targetDepartment", "create.noDepartment", "create.pickDepartment", "create.questionPlaceholderDepartment",
  "company.types.department", "company.typeHints.department", "company.randomHints.department", "company.pickDepartment", "company.errors.", // no department answers in family
  "play.chosen", "play.revealFactsDept", "play.specialHint", // company/special reveals
  "message.chat", // hidden in family
  "login.subtitle", "login.email", "login.demoHint", "manual.firstIntro", "manual.firstIntroOpen", // family: familySubtitle / familyDemoHint / firstIntroFamily
  "adminLogin.tabSso", // SSO tab label; family logins are manual (manual.tabLogin)
  "adminLogin.errors.sso_required", "errors.sso_required", "errors.sso_managed", "manual.errors.sso_managed", "security.ssoManaged", "accountDeletion.errors.sso", // SSO accounts exist only in company tenants
  "unknownTenant.", // unknown host: no tenant, no edition
  "privacy.placeholders", "privacy.operatorHint", // placeholder name {company} / the hoster's company
  "nav.company", "orgchart.", // company page + org chart: company tenants only (family uses the family tree)
  "create.boxDepartment", // department question box: hidden in family tenants
  "admin.companyOnly", // names the edition ("only in the Company Edition") on features unavailable in family
];

function deepMerge(base: Tree, over: Tree): Tree {
  const out: Tree = { ...base };
  for (const [k, v] of Object.entries(over)) {
    const b = out[k];
    out[k] = v && typeof v === "object" && !Array.isArray(v) && b && typeof b === "object" ? deepMerge(b as Tree, v as Tree) : v;
  }
  return out;
}

/** Drops the company branch of "{edition, select, family {…} other {…}}". */
function familyBranch(s: string): string {
  let out = s;
  for (;;) {
    const i = out.indexOf("{edition, select,");
    if (i < 0) return out;
    // find the matching closing brace of the select and keep only the family branch
    let depth = 0, end = i;
    for (; end < out.length; end++) {
      if (out[end] === "{") depth++;
      else if (out[end] === "}" && --depth === 0) break;
    }
    const sel = out.slice(i, end + 1);
    const f = sel.indexOf("family {");
    let fam = "";
    if (f >= 0) {
      let d = 0, j = f + "family ".length;
      const start = j + 1;
      for (; j < sel.length; j++) {
        if (sel[j] === "{") d++;
        else if (sel[j] === "}" && --d === 0) break;
      }
      fam = sel.slice(start, j);
    }
    out = out.slice(0, i) + fam + out.slice(end + 1);
  }
}

function offenders(messages: Tree): string[] {
  const m = deepMerge(messages, messages.familyOverrides as Tree);
  delete m.familyOverrides;
  const help = m.help as Tree & { sections: { id: string; body: string }[]; sectionOverrides?: Record<string, string> };
  // help page in family tenants: "selection" is replaced, sectionOverrides replace bodies
  help.sections = help.sections.filter((s) => s.id !== "selection").map((s) => ({ ...s, body: help.sectionOverrides?.[s.id] ?? s.body }));
  const out: string[] = [];
  const walk = (v: unknown, path: string) => {
    if (COMPANY_ONLY.some((p) => path.startsWith(p))) return;
    if (typeof v === "string") {
      const s = ALLOWED_PHRASES.reduce((x, p) => x.replaceAll(p, ""), familyBranch(v).replaceAll("TeamGuess", ""));
      if (FORBIDDEN.test(s)) out.push(`${path}: ${v.slice(0, 120)}`);
    } else if (Array.isArray(v)) v.forEach((x, i) => walk(x, `${path}${i}.`));
    else if (v && typeof v === "object") for (const [k, x] of Object.entries(v)) walk(x, path ? `${path}${k}${typeof x === "object" ? "." : ""}` : `${k}${typeof x === "object" ? "." : ""}`);
  };
  walk(m, "");
  return out;
}

for (const [locale, messages] of [["de", de], ["en", en]] as const) {
  test(`family wording has no company terms (${locale})`, () => {
    expect(offenders(messages as unknown as Tree)).toEqual([]);
  });
}
