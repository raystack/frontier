// https://docs.stripe.com/invoicing/overview#invoice-statuses
export const InvoiceStatusesMap = {
  draft: "Draft",
  open: "Open",
  paid: "Paid",
  void: "Void",
  uncollectible: "Uncollectible",
} as const;

export type InvoiceStatusKey = keyof typeof InvoiceStatusesMap;
