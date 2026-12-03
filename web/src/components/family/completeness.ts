"use client";
// "Sind das alle?" (children completeness): shared PUT handling for the to-do card and the person page.
import { useCallback } from "react";
import { useTranslations } from "next-intl";
import { errorCode } from "@/lib/api";
import { familyApi, useSetFamilyCompleteMutation } from "@/lib/familyApi";
import { useAppDispatch } from "@/lib/hooks";
import { useErrorMessage } from "@/lib/useSafe";
import { pushToast } from "@/lib/store";
import { usePointsToast } from "./common";

/** Confirms the shown children of a person as complete. 409 "changed" (children changed meanwhile): short info and
 *  a refetch of the person, the to-dos and the tree, so the user sees the current children before confirming again. */
export function useConfirmChildrenComplete() {
  const t = useTranslations("family.completeness");
  const dispatch = useAppDispatch();
  const errMsg = useErrorMessage();
  const pointsToast = usePointsToast();
  const [setComplete] = useSetFamilyCompleteMutation();
  return useCallback(async (id: string, childIds: string[]) => {
    try {
      pointsToast(await setComplete({ id, aspect: "children", childIds }).unwrap(), "person");
    } catch (e) {
      if (errorCode(e) === "changed") {
        dispatch(pushToast({ message: t("changed"), severity: "info" }));
        dispatch(familyApi.util.invalidateTags(["Family", "FamilyTodos"]));
      } else dispatch(pushToast({ message: errMsg(e), severity: "error" }));
    }
  }, [setComplete, pointsToast, dispatch, t, errMsg]);
}
