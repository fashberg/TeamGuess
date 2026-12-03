"use client";
// Page change → scroll to top (otherwise e.g. coming from the home page you'd stay at the bottom of /about).
// Anchor links (#invite, #invited) scroll to their target themselves.
import { useEffect } from "react";
import { usePathname } from "next/navigation";

export default function ScrollToTop() {
  const pathname = usePathname();
  useEffect(() => {
    if (!window.location.hash) window.scrollTo({ top: 0, left: 0, behavior: "instant" as ScrollBehavior });
  }, [pathname]);
  return null;
}
