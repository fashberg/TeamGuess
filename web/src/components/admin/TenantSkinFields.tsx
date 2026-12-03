"use client";
// Tenant appearance: default skin + which skins players may choose ("all" = all public skins).
// Private skins (the "company" skin built from the tenant's brand package) can only be allowed/assigned by super
// admins; tenant admins see an already assigned private skin read-only (they may keep it but not add one). The
// company skin is offered only once the tenant has a brand package (uploaded below, BrandPackageFields).
import { useTranslations } from "next-intl";
import { Box, Checkbox, Chip, FormControlLabel, MenuItem, Stack, Switch, TextField, Typography } from "@mui/material";
import SkinPreview from "@/components/SkinPreview";
import BrandPackageFields from "@/components/admin/BrandPackageFields";
import { SKIN_DEFS, isPrivateSkin, type Skin } from "@/theme";
import type { Brand } from "@/lib/brand";

export interface TenantSkinValue { skin: Skin; allowedSkins: Skin[] }

interface Props {
  value: TenantSkinValue;
  /** saved state: private skins already set up for the tenant stay selectable for tenant admins */
  saved?: { skin?: Skin; allowedSkins?: Skin[] };
  isSuper: boolean;
  onChange: (v: TenantSkinValue) => void;
  /** saved tenant (undefined while creating) and its brand package */
  tenantId?: string;
  brand?: Brand | null;
}

export default function TenantSkinFields({ value, saved, isSuper, onChange, tenantId, brand }: Props) {
  const t = useTranslations("admin");
  const all = value.allowedSkins.length === 0;
  // private skins usable here: super admins always, tenant admins only what was already set up for the tenant
  const usable = (id: Skin) => !isPrivateSkin(id) || isSuper || saved?.skin === id || !!saved?.allowedSkins?.includes(id);
  // shown at all: public skins + usable private ones (private skins of other tenants stay invisible to tenant admins)
  const defs = SKIN_DEFS.filter((d) => (!d.private || usable(d.id)) && (d.id !== "company" || !!brand));
  const label = (id: Skin) => (id === "company" && brand ? brand.name : t(`skins.${id}`));
  const ordered = (list: Skin[]) => SKIN_DEFS.map((d) => d.id).filter((id) => list.includes(id));
  const privateChip = <Chip size="small" variant="outlined" label={t("privateSkin")} sx={{ height: 20, fontSize: 11 }} data-testid="private-skin-chip" />;

  const setDefault = (skin: Skin) =>
    onChange({ skin, allowedSkins: all || value.allowedSkins.includes(skin) ? value.allowedSkins : ordered([...value.allowedSkins, skin]) });
  const setAll = (on: boolean) => onChange({ skin: value.skin,
    allowedSkins: on ? [] : ordered([...SKIN_DEFS.filter((d) => !d.private).map((d) => d.id), value.skin]) });
  const toggle = (id: Skin, on: boolean) =>
    onChange({ skin: value.skin, allowedSkins: ordered(on ? [...value.allowedSkins, id] : value.allowedSkins.filter((x) => x !== id)) });

  return (
    <Stack spacing={1} data-testid="tenant-skin-fields">
      <TextField select label={t("skin")} value={value.skin} data-testid="tenant-skin" helperText={t("skinHint")}
        onChange={(e) => setDefault(e.target.value as Skin)}
        slotProps={{ select: { renderValue: (v) => label(v as Skin) } }}>
        {defs.map((d) => (
          <MenuItem key={d.id} value={d.id} data-testid={`tenant-skin-option-${d.id}`}>
            <Stack direction="row" spacing={1.5} sx={{ alignItems: "center" }}>
              <SkinPreview skin={d.id} width={40} brand={brand ?? null} />
              <Typography>{label(d.id)}</Typography>
              {d.private && privateChip}
            </Stack>
          </MenuItem>
        ))}
      </TextField>
      <FormControlLabel control={<Switch checked={all} onChange={(e) => setAll(e.target.checked)} data-testid="tenant-skins-all" />}
        label={<><Typography>{t("allSkins")}</Typography>
          <Typography variant="caption" color="text.secondary" component="div">{t("allSkinsHint")}</Typography></>} />
      {!all && (
        <Box sx={{ display: "grid", gridTemplateColumns: "repeat(auto-fill, minmax(200px, 1fr))", gap: 0.5, pl: 1 }} data-testid="tenant-skins-list">
          {defs.map((d) => {
            const isDefault = d.id === value.skin;
            return (
              <FormControlLabel key={d.id} disabled={isDefault}
                control={<Checkbox checked={value.allowedSkins.includes(d.id)} onChange={(e) => toggle(d.id, e.target.checked)}
                  slotProps={{ input: { "data-testid": `tenant-skin-allow-${d.id}` } as object }} />}
                label={<Stack direction="row" spacing={1} sx={{ alignItems: "center" }}>
                  <SkinPreview skin={d.id} width={40} brand={brand ?? null} />
                  <Typography variant="body2">{label(d.id)}</Typography>
                  {d.private && privateChip}
                </Stack>} />
            );
          })}
        </Box>
      )}
      {!isSuper && <Typography variant="caption" color="text.secondary">{t("privateSkinOnlySuper")}</Typography>}
      <BrandPackageFields tenantId={tenantId} brand={brand} isSuper={isSuper} />
    </Stack>
  );
}
