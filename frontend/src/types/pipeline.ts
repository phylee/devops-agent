export type Pipeline = {
  ID: string;
  Revision: string;
  Name: string;
  Kind: 'jenkins' | 'github' | 'http';
  Source: string;
  Target: string;
  Ref: string;
  BranchParam: string;
  Multibranch: boolean;
  Inputs: Record<string, string> | null;
  HTTP: {
    WebhookOnly: boolean;
    TriggerURL: string;
    HistoryURL: string;
    Token: string;
    Headers: string;
    HistoryHeaders: string;
    Body: string;
    SuccessPath: string;
    SuccessValue: string;
    ListPath: string;
    StatusPath: string;
    StatusMap: string;
  };
};
