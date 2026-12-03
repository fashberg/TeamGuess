"use client";
import { Box } from "@mui/material";
import { useSkin } from "@/app/providers";

/** Large logo for login pages: the brand logo of the company skin (light/dark) or the TeamGuess icon. */
export default function SkinLogo({ height = 64 }: { height?: number }) {
  const { skin, brand } = useSkin();
  if (skin === "company" && brand?.logo) {
    return (
      <>
        <Box component="img" src={brand.logo.light} alt={brand.name} className="gw-logo-light-only" sx={{ height, maxWidth: "80%" }} />
        <Box component="img" src={brand.logo.dark} alt={brand.name} className="gw-logo-dark-only" sx={{ height, maxWidth: "80%" }} />
      </>
    );
  }
  return <Box component="img" src="/icon.svg" alt="" sx={{ width: height, height }} />;
}
