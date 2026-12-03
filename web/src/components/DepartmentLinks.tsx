"use client";
// A person's departments as links to the respective people list (primary first, comma-separated).
import { Fragment } from "react";
import Link from "next/link";
import { Link as MuiLink } from "@mui/material";
import { groupHref } from "@/lib/peopleApi";

/** All departments (primary first); falls back to the single (primary) department if no list is present. */
export const departmentList = (departments?: string[] | null, department?: string | null): string[] =>
  departments && departments.length ? departments : department ? [department] : [];

export default function DepartmentLinks({ departments, testId = "dept-link" }: { departments: string[]; testId?: string }) {
  return (
    <>
      {departments.map((d, i) => (
        <Fragment key={d}>
          {i > 0 && ", "}
          <MuiLink component={Link} href={groupHref("department", d)} underline="hover" color="inherit" data-testid={testId}>{d}</MuiLink>
        </Fragment>
      ))}
    </>
  );
}
