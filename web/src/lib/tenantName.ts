import { useMeQuery } from "@/lib/api";

/** Name of the signed-in user's tenant ("" before /me loaded) – for texts like "With {company} since". */
export function useTenantName(): string {
  const { data } = useMeQuery();
  return data?.tenant.name ?? "";
}
