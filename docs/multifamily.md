# Multiple family branches – visibility filtering (proposals)

Status: proposal 1 (personal radius, kinship metric) implemented and switchable per tenant (2026-10-26)

## Problem

First family members are testing the family edition and adding relatives from other family branches.
The tool effectively holds several family trees in one tenant. Example: my partner's cousin
should not see my parents, which my partner's father added.

## Starting point

`Graph.Kinship()` (`backend/internal/family/kinship.go`) already allows **at most one partner edge at the
start or end of a path** (≤ 5 steps, blood ≤ 6). For "partner's cousin → my parents" it already returns
"unrelated". Nothing filters on this yet.

## Proposal 1: Personal radius ("maximum distance")

- Tenant settings: `family_visibility_default` (e.g. 3) and `family_visibility_max` (e.g. 5).
- User setting "How far do I want to see my family?": a slider from 1 up to the tenant max. It starts at the default.
- Distance metric:
  - *Graph hops* (parent/child/partner edge = 1 each): easy to grasp, but a large radius jumps across
    any number of marriages. With 6 hops the cousin would see my parents after all.
  - *`Kinship.Steps`* (already exists; `DistAll` is memoized per graph version): paths across two
    marriages drop out automatically. **Recommended.**
- Admins see everything. Moderators use their own radius, including the moderation queue (only
  reports/suggestions about persons within their radius).
- Pros: simple, users control it themselves.
- Cons: a number is abstract, so the UI needs examples ("4 = cousins, great-aunts").

## Proposal 2: Explicit family branches

- An admin marks progenitors, e.g. "Müller family" and "Schmidt family". The app can suggest the topmost
  ancestors as candidates.
- Branch = all descendants of the progenitors + their partners.
- **A user sees every branch they are a member of.** My partner and I see both branches. Her cousin
  sees only the Schmidt branch, including me as a partner, but not my parents.
- Bonus: moderators per branch. Game questions and the leaderboard can be filtered per branch
  ("Who knows the Schmidt family best?").
- Pros: very intuitive for families, stable, nameable.
- Cons: an admin has to set it up. With many generations it is unclear where a branch starts.
  Persons with no link to any progenitors need a fallback.

## Proposal 3: "Real kinship" rule instead of a number

- Visible = everyone who has a kinship label relative to me:
  - my blood relatives and their partners,
  - my partners' blood relatives.
- No in-laws of in-laws. This is exactly the existing `Kinship()` definition.
- Optional tenant switches: "blood relatives up to degree X", "in-laws on/off".
- Pros: no configuration needed, easy to explain ("you see everyone you would call a relative").
  Visibility is symmetric (if A sees B, B sees A).
- Cons: less control for the individual user. Large families can still be very large.

## Recommendation

Use 3 as the base and 1 as a slider on top:
- distance = `Kinship.Steps`,
- "unrelated" is always invisible,
- slider from 2 up to the tenant max.

This is little new code and is guaranteed to solve the cousin example. Branches (2) can be added later as a
grouping for the leaderboard and questions.

## Anchors: "created by" / "invited by"

Problem: an invited person without any relation yet, or a relation deleted by mistake, would make a person
invisible – nobody could fix it from the player UI any more.

- Table `family_anchors` (migration 00048): login (`user_id` = creator/inviter) → person, kind `created` | `invited`.
  Recorded automatically when a player enters a person (not imports/admin panel, not the own person) and when a
  person gets linked to a login that signed up via someone's invite link (`referrals`); backfilled from existing data.
- **Not a kinship edge:** anchors never show up in the tree, labels, questions or distances. They only keep both sides
  visible to each other (mutual, not transitive: an anchor shows the anchored person, not their whole family).
- Only admins can remove an anchor (soft: `removed_at`, so the automatic recording never revives it) or restore it.
- Merging persons moves the anchors to the surviving person; tenant export/import includes them.

## Implementation status (2026-10-26) – active per tenant switch

- **Switch:** Admin → Tenants (family tenants only) → "Limit visibility by degree of kinship":
  `tenants.settings.familyVisibility {enabled, default, max}` (max 1..10, default 1..max; defaults 3/5 when unset).
  Off (or missing) = everyone sees everyone, exactly as before.
- **Player range:** settings page slider "How far do you want to see your family?" 1..max with example labels per step;
  `PUT /api/settings {familyRadius}` (0 = back to the tenant default), `GET /api/settings` →
  `familyVisibility {enabled, default, max, radius}` (null = filter off / company tenant). Stored in
  `user_settings.family_radius` (null = tenant default), clamped to the current max (`Tenant.FamilyRadius`).
- **Resolver:** `internal/famview` (`famview.For`): admins → nil (see everyone); everybody else, moderators included,
  gets a `family.View` = kinship steps within the radius (`family.Graph.VisibleFrom`, metric `kinship`) + anchored
  persons ("created by"/"invited by", not removed by an admin) + direct social edges + pets of visible persons.
  Self-attachments (a relation a player entered between their own person and someone they did not create) only count
  once confirmed. Viewers without a person node only see their anchored persons.
- **Claim confirmation (optional, default off):** `familyVisibility.confirmClaims` (tenant switch "Require confirmation
  of claims", only with the filter on). Claiming an existing person ("Are you …?") stays pending until a
  moderator/admin approves it in the family moderation queue (item type `claim`; reject unlinks the login) or whoever
  entered the person confirms it (to-do `confirm_claim`, `POST /api/family/persons/{id}/confirm-claim`). Meanwhile
  `/api/me` → `family.claimPending` (notice on home and family page) and the player sees only themselves and their own
  entries – otherwise a stranger with the join link could claim grandma and see everything.
- **Filtered:** family API (person lists/search, person pages, options), tree (`hiddenCount` →
  hint "N more relatives are hidden" linking to the settings), to-dos, game questions **and** answer options
  (`409 family_view_too_small` when too few persons are in view → notice linking to /family and /settings),
  a **personal question of the day** per player (created on their first call of the day, `personal: true` →
  "Your question of the day"), leaderboards, and the family moderation queue for moderators.
- **Admin test in the tree** (flask button, tenant/super admins only): radius slider 1..10 (starts enabled at the
  tenant default when the filter is on), metric toggle (`kinship` / `hops` for comparison); selecting a person fades
  out everyone they would not see and lists the visible persons by distance plus the person's anchors
  (remove/restore). API: `GET /api/admin/family/visibility/{id}?radius=&metric=`,
  `DELETE /api/admin/family/anchors/{id}`, `POST /api/admin/family/anchors/{id}/restore`.
- **Docs:** help section "Who you see" (family edition), README (Family edition → visibility filter), family privacy
  texts (`backend/internal/api/defaults/privacy_family_*.txt`).

## Cross-cutting concerns (any variant)

- **Where the filter applies:** directory, tree view (cut at the boundary, with a hint like
  "+12 more relatives"), game questions *and* answer options, todos, search, leaderboard, moderation
  queue, invite/claim. Filter centrally in the graph loading layer (`family_handlers`) and in the game
  directory, not in every handler.
- **Duplicates:** if grandma is invisible to me, I might add her a second time. The duplicate check
  should search all persons but only show a minimal hint ("already exists – request a link").
- **Edge cases:**
  - persons I created myself always stay visible to me (including unconnected islands);
  - users without a person node yet only see their own entries.
- **Privacy / docs:** add a paragraph to the help page, README and the privacy texts
  (`backend/internal/api/defaults/privacy_*.txt`).
