export interface ApiKeyVerificationPayload {method:'password';password:string;code?:string}
export interface ApiKeyVerificationFactors {available_methods:string[];required?:boolean;totp_enabled?:boolean}
export function needsKeyVerification(f:ApiKeyVerificationFactors|null):boolean{return Boolean(f?.required)}
export const teamKeyVerificationAPI={getVerificationFactors:async():Promise<ApiKeyVerificationFactors>=>({available_methods:['password'],required:true})}
