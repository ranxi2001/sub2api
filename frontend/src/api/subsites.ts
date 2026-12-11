import {apiClient} from './client'
export interface Subsite {id:number;owner_user_id:number;site_name:string;site_subtitle:string;logo_url:string;contact_url:string;footer_text:string;status:string}
export interface SubsiteDomain {id:number;domain:string;status:string;verification_token?:string}
export interface SubsiteGroup {group_id:number;group_name:string;enabled:boolean;display_name:string;purchase_multiplier:number;sell_multiplier:number}
export interface SubsiteCustomer{id:number;username:string;email:string;status:string;balance:number}
export interface SubsiteEntry{id:number;user_id:number;group_id:number;actual_cost:number;purchase_amount:number;commission_amount:number;settlement_status:string;created_at:string}
export interface SubsiteLedger{totals:{commission:number;pending:number;settled:number};entries:SubsiteEntry[]}
export const subsitesAPI={
 list:async()=> (await apiClient.get<Subsite[]>('/my-sites')).data,
 create:async(site_name:string)=>(await apiClient.post<Subsite>('/my-sites',{site_name})).data,
 brand:async(id:number,data:Subsite)=>(await apiClient.put(`/my-sites/${id}/brand`,data)).data,
 domains:async(id:number)=>(await apiClient.get<SubsiteDomain[]>(`/my-sites/${id}/domains`)).data,
 addDomain:async(id:number,domain:string)=>(await apiClient.post<SubsiteDomain>(`/my-sites/${id}/domains`,{domain})).data,
 verify:async(id:number,domain:number)=>(await apiClient.post(`/my-sites/${id}/domains/${domain}/verify`)).data,
 groups:async(id:number)=>(await apiClient.get<SubsiteGroup[]>(`/my-sites/${id}/groups`)).data,
 saveGroup:async(id:number,group:SubsiteGroup)=>(await apiClient.put(`/my-sites/${id}/groups`,group)).data,
 customers:async(id:number)=>(await apiClient.get<SubsiteCustomer[]>(`/my-sites/${id}/customers`)).data,
 ledger:async(id:number)=>(await apiClient.get<SubsiteLedger>(`/my-sites/${id}/ledger`)).data,
}
