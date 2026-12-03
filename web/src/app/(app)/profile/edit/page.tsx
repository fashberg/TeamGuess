"use client";
// Edit profile (manual tenants) – also the mandatory step after the first login while the profile is incomplete.
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useTranslations } from "next-intl";
import { Alert, Box, Button, Card, CardContent, CircularProgress, Divider, Stack, Typography } from "@mui/material";
import { api, useLogoutMutation, useMeQuery } from "@/lib/api";
import { useAppDispatch } from "@/lib/hooks";
import { useDeleteMyPhotoMutation, useMyProfileQuery, usePutMyPhotoMutation, usePutMyProfileMutation } from "@/lib/manualApi";
import ProfileForm, { PhotoEditor, usePhotoError } from "@/components/ProfileForm";
import { useEdition } from "@/lib/useEdition";
import { useFamilyPersonQuery } from "@/lib/familyApi";
import WhoAreYou from "@/components/family/WhoAreYou";
import FamilyPersonForm from "@/components/family/FamilyPersonForm";

export default function ProfileEditPage() {
  const t = useTranslations("profileEdit");
  const tc = useTranslations("common");
  const tn = useTranslations("nav");
  const router = useRouter();
  const dispatch = useAppDispatch();
  const { data: me } = useMeQuery();
  const { data, error, isLoading } = useMyProfileQuery();
  const [put] = usePutMyProfileMutation();
  const [putPhoto] = usePutMyPhotoMutation();
  const [delPhoto] = useDeleteMyPhotoMutation();
  const [logout] = useLogoutMutation();
  const photoErr = usePhotoError();
  // Family tenants: "Who are you?" until a person is linked, then the person form (§5.1)
  const family = useEdition() === "family" && !me?.user.guest;
  const personId = me?.family?.personId ?? null;
  const { data: own, isLoading: ownLoading } = useFamilyPersonQuery({ id: personId ?? "" }, { skip: !family || !personId });
  const doLogout = async () => {
    await logout().unwrap().catch(() => undefined);
    dispatch(api.util.resetApiState());
    router.replace("/login");
  };
  if (me && family) {
    const forced = me.profileComplete === false || !personId;
    return (
      <Stack spacing={2}>
        <Typography variant="h4">{forced ? t("completeTitle") : t("title")}</Typography>
        {forced && <Alert severity="info" data-testid="profile-complete-hint">{t("familyCompleteHint", { tenant: me.tenant.name })}</Alert>}
        {!personId ? (
          <WhoAreYou givenName={me.user.givenName} surname={me.user.surname} onDone={() => dispatch(api.util.invalidateTags(["Me"]))}
            extraActions={<Button color="inherit" onClick={doLogout}>{tn("logout")}</Button>} />
        ) : ownLoading || !own ? <CircularProgress /> : (
          <Card><CardContent>
            <FamilyPersonForm person={own.person} self canPrivate submitLabel={forced ? t("completeSubmit") : tc("save")}
              onSaved={async () => {
                dispatch(api.util.updateQueryData("me", undefined, (d) => { d.profileComplete = true; }));
                // first completion (e.g. after an invitation) → home page; wait for the fresh /me first, otherwise
                // AppShell may still see the incomplete profile and bounce back to this form (production builds)
                if (forced) await dispatch(api.endpoints.me.initiate(undefined, { forceRefetch: true, subscribe: false })).unwrap().catch(() => undefined);
                router.replace(forced ? "/" : "/profile");
              }}
              extraActions={forced ? <Button color="inherit" onClick={doLogout}>{tn("logout")}</Button>
                : <Button component={Link} href="/profile">{tc("cancel")}</Button>} />
          </CardContent></Card>
        )}
      </Stack>
    );
  }
  if (!me || isLoading) return <CircularProgress />;
  if (error || !data) return <Alert severity="error">{tc("error")}</Alert>;
  const forced = !data.profile.complete;
  // imported photo (no upload allowed): the crop can still be adjusted
  const cropOnly = !data.photoUpload && !!data.profile.photo && !me.tenant.demo;
  if (!data.editable && !data.photoUpload && !cropOnly) return <Alert severity="info">{t("notEditable")}</Alert>;

  return (
    <Stack spacing={2}>
      <Typography variant="h4">{forced ? t("completeTitle") : t("title")}</Typography>
      {forced && <Alert severity="info" data-testid="profile-complete-hint">{t("completeHint", { tenant: me.tenant.name })}</Alert>}
      <Card>
        <CardContent>
          <Stack spacing={2.5}>
            {(data.photoUpload || cropOnly) && (
              <>
                <Box>
                  <Typography variant="subtitle2" sx={{ mb: 1 }}>{t("photo")}</Typography>
                  <PhotoEditor name={me.user.displayName} photo={data.profile.photo} cropTarget={{ base: "/me/photo" }} cropOnly={cropOnly}
                    onUpload={async (b) => { try { await putPhoto(b).unwrap(); } catch (e) { throw photoErr(e); } }}
                    onDelete={async () => { try { await delPhoto().unwrap(); } catch (e) { throw photoErr(e); } }} />
                </Box>
                {data.editable && <Divider />}
              </>
            )}
            {!data.editable && <Button component={Link} href="/profile" sx={{ alignSelf: "flex-end" }}>{tc("back")}</Button>}
            {data.editable && <ProfileForm profile={data.profile} submitLabel={forced ? t("completeSubmit") : tc("save")}
              onSubmit={async (body) => {
                await put(body).unwrap();
                // Mark as complete immediately, otherwise AppShell redirects back here until the refetch
                dispatch(api.util.updateQueryData("me", undefined, (d) => { d.profileComplete = true; }));
                if (forced) await dispatch(api.endpoints.me.initiate(undefined, { forceRefetch: true, subscribe: false })).unwrap().catch(() => undefined);
                router.replace(forced ? "/" : "/profile");
              }}
              extraActions={forced
                ? <Button color="inherit" onClick={doLogout}>{tn("logout")}</Button>
                : <Button component={Link} href="/profile">{tc("cancel")}</Button>} />}
          </Stack>
        </CardContent>
      </Card>
    </Stack>
  );
}
