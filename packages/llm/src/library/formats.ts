const LIBRARY_SUPPORTED_EXTENSIONS = [
  ".pdf",
  ".docx",
  ".pptx",
  ".xlsx",
  ".csv",
  ".md",
  ".markdown",
  ".txt",
] as const;
export const LIBRARY_UPLOAD_ACCEPT = LIBRARY_SUPPORTED_EXTENSIONS.join(",");
