import { useId, type ReactNode } from "react";

interface FieldProps {
  label: string;
  error?: string;
  children: (props: { id: string; "aria-invalid": boolean; "aria-describedby": string | undefined }) => ReactNode;
}

export function Field({ label, error = "", children }: FieldProps) {
  const id = useId();
  const errorId = `${id}-error`;
  return (
    <div className="form-field">
      <label htmlFor={id}>{label}</label>
      {children({ id, "aria-invalid": error !== "", "aria-describedby": error !== "" ? errorId : undefined })}
      {error !== "" && (
        <p id={errorId} className="field-error">
          {error}
        </p>
      )}
    </div>
  );
}
