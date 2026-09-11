import sharp from 'sharp';
import type { PhotoReader } from './order-photos.js';
import { RegistryError } from './devices/types.js';
export class Thumbnails {
 private readonly cache=new Map<string,{body:Buffer;expires:number}>();
 private readonly pending=new Map<string,Promise<Buffer>>();
 private epoch=0;
 invalidate(key:string):void {this.epoch++;const cached=this.cache.get(key);if(cached){this.bytes-=cached.body.length;this.cache.delete(key);}}
 private bytes=0;
 private active=0;
 private readonly waiters:(()=>void)[]=[];
 constructor(private readonly read:PhotoReader,private readonly now=Date.now) {}
 async get(key:string):Promise<Buffer> {
  const cached=this.cache.get(key);
  if(cached && cached.expires>this.now()){this.cache.delete(key);this.cache.set(key,cached);return cached.body;}
  if(cached){this.bytes-=cached.body.length;this.cache.delete(key);}
  const existing=this.pending.get(key);if(existing)return existing;
  if(this.pending.size>=16)throw new RegistryError(429,'Thumbnail generation is busy. Try again.');
  const task=this.generate(key,this.epoch);this.pending.set(key,task);
  try{return await task;}finally{this.pending.delete(key);}
 }
 private async generate(key:string,epoch:number) {
  if(this.active>=2)await new Promise<void>(resolve=>this.waiters.push(resolve));
  else this.active++;
  try { return await this.process(key,epoch); }
  finally{const next=this.waiters.shift();if(next)next();else this.active--;}
 }
 private async process(key:string,epoch:number) {
  const image=await this.read(key);
  if(image.body.byteLength>10*1024*1024)throw new Error('Image too large');
  const bytes=Buffer.from(image.body);
  if(bytes[0]===0x1f && bytes[1]===0x8b)throw new Error('Compressed SVG is unsupported');
  const text=bytes.toString('utf8');
  if(text.trimStart().startsWith('<') && /<!DOCTYPE|<!ENTITY|(?:href|src)\s*=|url\s*\(/i.test(text))throw new Error('External SVG references are unsupported');
  const body=await sharp(image.body,{limitInputPixels:40_000_000,animated:false}).rotate().resize({width:640,height:480,fit:'inside',withoutEnlargement:true}).webp({quality:76,effort:3}).timeout({seconds:5}).toBuffer();
  while(this.cache.size && (this.cache.size>=128 || this.bytes+body.length>8*1024*1024)) {
   const key=this.cache.keys().next().value!;this.bytes-=this.cache.get(key)!.body.length;this.cache.delete(key);
  }
  if(epoch===this.epoch && body.length<=8*1024*1024){this.cache.set(key,{body,expires:this.now()+60000});this.bytes+=body.length;}
  return body;
 }
}
