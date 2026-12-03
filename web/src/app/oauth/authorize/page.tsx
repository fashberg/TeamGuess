"use client";
// OAuth 2.1 authorization endpoint of the MCP server (backend: internal/api/oauth.go): an AI assistant (e.g. Claude)
// sends the user here; after the normal TeamGuess login the user allows or denies access (family: their family tree;
// company staff: user data, questions, reports) and is sent back to the assistant's redirect URI. Not signed in → login first, then back here (lib/oauthReturn.ts).
import { Suspense, useEffect, useState } from "react";
import { useRouter, useSearchParams } from "next/navigation";
import { useTranslations } from "next-intl";
import { Alert, Box, Button, Card, CardContent, CircularProgress, Stack, Typography } from "@mui/material";
import SmartToyRoundedIcon from "@mui/icons-material/SmartToyRounded";
import { errorCode, useMeQuery } from "@/lib/api";
import { useOauthAuthorizeMutation, useOauthClientQuery } from "@/lib/aiConnectionsApi";
import { saveOAuthReturn } from "@/lib/oauthReturn";
import { mcpAvailable, mcpStaffOnly } from "@/lib/mcp";
import EditionMessages from "@/components/EditionMessages";

function Consent() {
  const t = useTranslations("oauth");
  const router = useRouter();
  const params = useSearchParams();
  const clientId = params.get("client_id") ?? "";
  const redirectUri = params.get("redirect_uri") ?? "";
  const { data: client, error: clientError, isLoading: clientLoading } = useOauthClientQuery({ clientId, redirectUri }, { skip: !clientId || !redirectUri });
  const { data: me, error: meError, isLoading: meLoading } = useMeQuery();
  const [authorize, { isLoading: sending, error: sendError }] = useOauthAuthorizeMutation();
  const [leaving, setLeaving] = useState(false);

  const unauthorized = (meError as { status?: number } | undefined)?.status === 401;
  useEffect(() => {
    if (!unauthorized) return;
    saveOAuthReturn(window.location.pathname + window.location.search);
    router.replace("/login");
  }, [unauthorized, router]);

  const decide = async (approve: boolean) => {
    try {
      const res = await authorize({
        clientId, redirectUri, approve,
        responseType: params.get("response_type") ?? "",
        codeChallenge: params.get("code_challenge") ?? "",
        codeChallengeMethod: params.get("code_challenge_method") ?? "",
        state: params.get("state") ?? undefined,
        resource: params.get("resource") ?? undefined,
        scope: params.get("scope") ?? undefined,
      }).unwrap();
      setLeaving(true);
      window.location.assign(res.redirect);
    } catch { /* shown below */ }
  };

  const invalid = !clientId || !redirectUri || (clientError && errorCode(clientError) !== "mcp_unavailable");
  const unavailable = errorCode(clientError) === "mcp_unavailable" || errorCode(sendError) === "mcp_unavailable"
    || (!!me && !mcpAvailable(me));
  const staffOnly = errorCode(sendError) === "mcp_staff_only" || (!errorCode(clientError) && mcpStaffOnly(me));

  let body: React.ReactNode;
  if (invalid) body = <Alert severity="error" data-testid="oauth-invalid">{t("invalid")}</Alert>;
  else if (staffOnly) body = <Alert severity="warning" data-testid="oauth-staff-only">{t("staffOnly")}</Alert>;
  else if (unavailable) body = <Alert severity="warning" data-testid="oauth-unavailable">{t("unavailable")}</Alert>;
  else if (clientLoading || meLoading || unauthorized || !me || !client || leaving) body = <Box sx={{ textAlign: "center", py: 3 }}><CircularProgress /></Box>;
  else body = (
    <Stack spacing={2}>
      <Typography variant="body1">{t.rich("request", { client: client.clientName, b: (c) => <b>{c}</b> })}</Typography>
      <Alert severity="info" icon={false}><b>{t("scope")}</b></Alert>
      <Typography variant="body2" color="text.secondary">{t("detail")}</Typography>
      <Typography variant="caption" color="text.secondary">
        {t("signedInAs", { name: me.user.displayName, tenant: me.tenant.name })} · {t("redirectTo", { host: client.redirectHost })}
      </Typography>
      {sendError && <Alert severity="error">{t("failed")}</Alert>}
      <Stack direction="row" spacing={1} sx={{ justifyContent: "flex-end" }}>
        <Button onClick={() => decide(false)} disabled={sending} data-testid="oauth-deny">{t("deny")}</Button>
        <Button variant="contained" onClick={() => decide(true)} disabled={sending} data-testid="oauth-allow">{t("allow")}</Button>
      </Stack>
    </Stack>
  );

  return (
    <Box sx={{ minHeight: "100dvh", display: "grid", placeItems: "center", p: 2, bgcolor: "background.default" }}>
      <Card sx={{ maxWidth: 480, width: "100%" }}>
        <CardContent>
          <Stack direction="row" spacing={1.5} sx={{ alignItems: "center", mb: 2 }}>
            <SmartToyRoundedIcon color="primary" />
            <Typography variant="h5">{t("title")}</Typography>
          </Stack>
          {body}
        </CardContent>
      </Card>
    </Box>
  );
}

/** Family wording (familyOverrides.oauth) once the tenant is known – this page lives outside the app shell. */
function EditionConsent() {
  const { data: me } = useMeQuery();
  return <EditionMessages family={me?.tenant.edition === "family"}><Consent /></EditionMessages>;
}

export default function OAuthAuthorizePage() {
  return <Suspense><EditionConsent /></Suspense>;
}
