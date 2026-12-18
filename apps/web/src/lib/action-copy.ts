export function actionApprovalAttribution(approverPhrase: string): string {
  return approverPhrase.startsWith("rule ")
    ? `Run by ${approverPhrase}`
    : `Approved by ${approverPhrase}`;
}
