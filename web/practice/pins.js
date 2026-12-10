export async function practicePins(method='GET', item) {
  const res=await fetch('/api/practice/pins',{
    method,headers:method==='GET'?{}:{'Content-Type':'application/json','X-Weazl-Request':'1'},
    body:item ? JSON.stringify(item) : undefined
  });
  if(!res.ok)throw Error(res.status===401?'Sign in again to open your practice queue.':'Could not update the practice queue. Try again.');
  return (await res.json()).items;
}
export function queueCover(pin) {
  if(pin.source==='youtube')return '/api/practice/youtube/'+encodeURIComponent(pin.id)+'/cover';
  return pin.coverArt?'/api/media/cover?'+new URLSearchParams({id:pin.coverArt}):'/appicon.png';
}
export async function bindPin(button,item,message) {
  let pinned=false,known=false;
  const sync=items=>{
    pinned=items.some(p=>p.source===item.source&&p.id===item.id);
    known=true;
    button.textContent=pinned?'Unpin from practice queue':'Pin to practice queue';
    button.setAttribute('aria-pressed',String(pinned));
  };
  button.disabled=true;
  button.onclick=async()=>{
    button.disabled=true;
    try{
      if(!known)sync(await practicePins());
      else sync(await practicePins(pinned?'DELETE':'PUT',item));
      message('');
    }catch(err){message(err.message);}
    finally{button.disabled=false;}
  };
  try{sync(await practicePins());}
  catch(err){button.textContent='Reload pin status';message(err.message);}
  finally{button.disabled=false;}
}
