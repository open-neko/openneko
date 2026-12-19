import { Alert, AlertDescription } from "@/components/ui/alert";

export function SetupKeyNotice() {
  return (
    <Alert variant="warning" role="status" className="mb-3">
      <AlertDescription>
        The setup key still opens this install. It stops when an administrator signs in.
      </AlertDescription>
    </Alert>
  );
}
