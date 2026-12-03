"use client";
// "Meine Familie" on /profile: closest relatives + add person / add relation.
import { useState } from "react";
import Link from "next/link";
import { useLocale, useTranslations } from "next-intl";
import { Button, Card, CardContent, Skeleton, Stack, Typography } from "@mui/material";
import PersonAddAlt1RoundedIcon from "@mui/icons-material/PersonAddAlt1Rounded";
import LinkRoundedIcon from "@mui/icons-material/LinkRounded";
import AccountTreeRoundedIcon from "@mui/icons-material/AccountTreeRounded";
import { useFamilyPersonQuery } from "@/lib/familyApi";
import AddPersonDialog from "./AddPersonDialog";
import AddRelationDialog from "./AddRelationDialog";
import Relatives, { CLOSE_GROUPS } from "./Relatives";

export default function MyFamilyCard({ personId, name, canContribute }: { personId: string; name: string; canContribute: boolean }) {
  const t = useTranslations("family");
  const { data, isLoading } = useFamilyPersonQuery({ id: personId, lang: useLocale() });
  const [addPerson, setAddPerson] = useState(false);
  const [addRel, setAddRel] = useState(false);
  const empty = !!data && CLOSE_GROUPS.every((g) => !data.relatives[g]?.length);
  return (
    <Card data-testid="my-family">
      <CardContent>
        <Stack direction="row" spacing={1} sx={{ alignItems: "center", mb: 1.5 }}>
          <Typography variant="h6" sx={{ flex: 1 }}>{t("myFamily")}</Typography>
          <Button size="small" component={Link} href="/family/tree" startIcon={<AccountTreeRoundedIcon />}>{t("tree")}</Button>
        </Stack>
        {isLoading && <Skeleton height={80} />}
        {data && <Relatives relatives={data.relatives} groups={CLOSE_GROUPS} />}
        {empty && <Typography color="text.secondary" data-testid="my-family-empty">{t("myFamilyEmpty")}</Typography>}
        {canContribute && (
          <Stack direction="row" spacing={1} sx={{ mt: 2, flexWrap: "wrap", rowGap: 1 }}>
            <Button variant="contained" startIcon={<PersonAddAlt1RoundedIcon />} onClick={() => setAddPerson(true)} data-testid="add-person">{t("addPersonShort")}</Button>
            <Button variant="outlined" startIcon={<LinkRoundedIcon />} onClick={() => setAddRel(true)} data-testid="add-relation">{t("addRelationShort")}</Button>
          </Stack>
        )}
      </CardContent>
      {addPerson && <AddPersonDialog open onClose={() => setAddPerson(false)} preset={{ ofPersonId: personId, ofPersonName: name }} />}
      {addRel && <AddRelationDialog open onClose={() => setAddRel(false)} person={{ id: personId, name, kind: "person" }} />}
    </Card>
  );
}
