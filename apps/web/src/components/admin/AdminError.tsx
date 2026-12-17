import { Alert } from "@/components/ui/alert";

export function AdminError({ message }: { message: string | null }) {
  if (!message) return null;
  return (
    <Alert variant="destructive" className="mb-4">
      {message}
    </Alert>
  );
}
