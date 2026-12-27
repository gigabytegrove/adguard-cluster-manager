// Pure draft operations. No selection mutates another provider or custom entry.
export function toggleAddresses(current:string[], entries:string[], enable:boolean):string[]{
  return enable?[...new Set([...current,...entries])]:current.filter(x=>!entries.includes(x))
}
export function moveAddress(current:string[],index:number,offset:number):string[]{
  const next=[...current],target=index+offset
  if(index<0||index>=next.length||target<0||target>=next.length)return next
  ;[next[index],next[target]]=[next[target],next[index]]
  return next
}
export function appendCustom(current:string[],text:string):string[]{
  return toggleAddresses(current,text.split(/\r?\n/).map(x=>x.trim()).filter(Boolean),true)
}
