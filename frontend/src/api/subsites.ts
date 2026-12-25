import {apiClient} from './client'

export interface Subsite {rebate_mode?: 'resale' | 'self';id:number;owner_user_id:number;site_name:string;site_subtitle:string;logo_url:string;contact_url:string;footer_text:string;status:string;admin_password_set?:boolean;opening_fee_amount?:number;opening_fee_status?:string}
export interface SubsiteDomain {id:number;domain:string;status:string;kind?:string;verification_token?:string}
export interface SubsiteGroup {group_id:number;group_name:string;enabled:boolean;display_name:string;purchase_multiplier:number;sell_multiplier:number}
export interface SubsiteCustomer{id:number;username:string;email:string;status:string;balance:number}
export interface SubsiteEntry{id:number;user_id:number;group_id:number;actual_cost:number;purchase_amount:number;commission_amount:number;settlement_status:string;created_at:string}
export interface SubsiteLedger{totals:{commission:number;pending:number;settled:number};entries:SubsiteEntry[]}
export interface SubsiteOpeningConfig {enabled:boolean;opening_fee:number;platform_domain_suffixes:string[];platform_prefix_min_length:number;platform_reserved_prefixes:string[]}
export interface SubsiteCreatePayload {site_name:string;logo_url?:string;domain_mode?:string;platform_prefix?:string;platform_suffix?:string;custom_domain?:string;admin_password:string;turnstile_token?:string;tencent_ticket?:string;tencent_randstr?:string}
export interface SubsiteOpeningResult {site:Subsite;domain?:SubsiteDomain}
export const subsitesAPI={
 list:async()=> (await apiClient.get<Subsite[]>('/my-sites')).data,
 openingConfig:async()=> (await apiClient.get<SubsiteOpeningConfig>('/my-sites/opening-config')).data,
 create:async(payload:SubsiteCreatePayload)=>(await apiClient.post<SubsiteOpeningResult>('/my-sites',payload)).data,
 brand:async(id:number,data:Subsite)=>(await apiClient.put(`/my-sites/${id}/brand`,data)).data,
 domains:async(id:number)=>(await apiClient.get<SubsiteDomain[]>(`/my-sites/${id}/domains`)).data,
 addDomain:async(id:number,domain:string)=>(await apiClient.post<SubsiteDomain>(`/my-sites/${id}/domains`,{domain})).data,
 verify:async(id:number,domain:number)=>(await apiClient.post(`/my-sites/${id}/domains/${domain}/verify`)).data,
 groups:async(id:number)=>(await apiClient.get<SubsiteGroup[]>(`/my-sites/${id}/groups`)).data,
 saveGroup:async(id:number,group:SubsiteGroup)=>(await apiClient.put(`/my-sites/${id}/groups`,group)).data,
 customers:async(id:number)=>(await apiClient.get<SubsiteCustomer[]>(`/my-sites/${id}/customers`)).data,
 ledger:async(id:number)=>(await apiClient.get<SubsiteLedger>(`/my-sites/${id}/ledger`)).data,
}
