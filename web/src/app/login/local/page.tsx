"use client";
import { Suspense } from "react";
import LoginScreen from "@/components/LoginScreen";

/** /login/local: local login (admin + dev if enabled) – never redirects to SSO, even in single-tenant mode. */
export default function LocalLoginPage() {
  return <Suspense><LoginScreen local /></Suspense>;
}
