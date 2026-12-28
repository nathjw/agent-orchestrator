import { screen } from "@testing-library/react";
import type userEvent from "@testing-library/user-event";

type User = ReturnType<typeof userEvent.setup>;

export async function pickWorkflow(user: User, picker: HTMLElement, ref: string) {
	await user.click(picker);
	if (!ref) return user.click(await screen.findByRole("button", { name: "Default" }));
	const input = await screen.findByRole("searchbox", { name: "Search workflows and versions" });
	await user.type(input, ref);
	await user.keyboard("{Enter}");
}

export async function duplicateWorkflow(user: User) {
	await user.click(screen.getByRole("button", { name: "Duplicate as new" }));
	await user.click(await screen.findByRole("button", { name: "Create draft" }));
}

// Supply the standard catalogue and counted preview to launch tests. Keep custom
// catalogues and version-specific previews under each test's control.
export function launchClient(get: (...args: unknown[]) => unknown, post: (...args: unknown[]) => unknown) {
	const definition = {ref:"ao.implementation@1",taskType:"implementation",published:true,revision:0,
		requirements:{brief:{type:"Text"},files:{type:"Artifact[]"}}};
	return {
		GET: async (path:string, ...args:unknown[]) => {
			if(!path.endsWith("/workflows") && !path.endsWith("/task-types"))return get(path,...args);
			const result = await get(path,...args) as {data?:{definitions?:typeof definition[];types?:{type:string}[]}};
			if(path.endsWith("/task-types")){
				const types=result?.data?.types??[];
				return {data:{types:types.some(t=>t.type==="implementation")?types:[...types,{type:"implementation",workflowRefs:[definition.ref]}]}};
			}
			if(result?.data?.definitions){
 const {definitions}=result.data;
 return definitions.some(d=>d.ref===definition.ref) ? result :
 {data:{...result.data,definitions:[...definitions,definition]}};
 }
			return {data:{definitions:[definition],launchChecks:true,launchInputs:true,delegateReaderKeys:true}};
		},
		POST:(path:string,req:{body?:{operation?:string;definition?:{ref?:string;revision?:number}}}) =>
			path.endsWith("/workflows") && req.body?.operation==="preview" && req.body.definition?.ref===definition.ref && req.body.definition.revision===0
				? Promise.resolve({data:{definition,readerKey:"checked",width:1,maxTurns:1}}) : post(path,req),
	};
}
