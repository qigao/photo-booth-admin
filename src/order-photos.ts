import { S3Client, GetObjectCommand, DeleteObjectCommand, HeadObjectCommand } from '@aws-sdk/client-s3';
import { getSignedUrl } from '@aws-sdk/s3-request-presigner';
export type PhotoSigner = (key: string, expiresInSeconds?:number) => Promise<string>;
export type PhotoReader = (key: string) => Promise<{body: Uint8Array; contentType: string}>;
export type PhotoDeleter = (key: string) => Promise<void>;
export function photoHttpTimeout():number {
 const value=process.env.FRAME_PHOTO_HTTP_TIMEOUT_MS??'15000';
 if(!/^\d+$/.test(value)||!Number.isSafeInteger(Number(value))||Number(value)<1000||Number(value)>120000)throw new Error('FRAME_PHOTO_HTTP_TIMEOUT_MS must be 1000–120000');
 return Number(value);
}
function configuredClient(deleting=false) {
  const bucket=process.env.FRAME_PHOTO_BUCKET,region=process.env.AWS_REGION;
  if(!bucket || !region) return undefined;
  const endpoint=process.env.FRAME_S3_ENDPOINT;
  if(endpoint) {
    const url=new URL(endpoint);
    if(url.protocol!=='https:' || url.username || url.password || url.search || url.hash || url.pathname!=='/') throw new Error('FRAME_S3_ENDPOINT must be an HTTPS origin');
  }
  if(deleting && (!process.env.FRAME_S3_DELETE_ACCESS_KEY || !process.env.FRAME_S3_DELETE_SECRET_KEY)) return undefined;
  const client=new S3Client({region,endpoint,credentials:deleting ? {accessKeyId:process.env.FRAME_S3_DELETE_ACCESS_KEY!,secretAccessKey:process.env.FRAME_S3_DELETE_SECRET_KEY!}:undefined,forcePathStyle:process.env.FRAME_S3_FORCE_PATH_STYLE==='true'});
  return {client,bucket};
}

export function configuredPhotoSigner(): PhotoSigner | undefined {
 const config=configuredClient();if(!config)return undefined;
 return (key,expiresIn=60)=>{if(!Number.isSafeInteger(expiresIn)||expiresIn<15||expiresIn>900)throw new Error('Invalid photo signature lifetime');return getSignedUrl(config.client,new GetObjectCommand({Bucket:config.bucket,Key:key,ResponseContentDisposition:'attachment'}),{expiresIn});};
}

export function configuredPhotoHealthProbe(): ((signal?:AbortSignal)=>Promise<'healthy'>)|undefined {
 const config=configuredClient(),key=process.env.FRAME_HEALTH_S3_KEY;
 if(!config||!key)return undefined;
 if(key.length>1024||/[\r\n\0]/.test(key))throw new Error('Invalid health sentinel key');
 return async(signal)=>{await config.client.send(new HeadObjectCommand({Bucket:config.bucket,Key:key}),{abortSignal:signal??AbortSignal.timeout(1000)});return 'healthy';};
}
export function configuredPhotoReader(): PhotoReader | undefined {
 const config=configuredClient();if(!config)return undefined;const timeout=photoHttpTimeout();
 return async key=>{
  const object=await config.client.send(new GetObjectCommand({Bucket:config.bucket,Key:key}),{abortSignal:AbortSignal.timeout(timeout)});
  const type=object.ContentType?.split(';')[0].trim();
  if(!object.Body) throw new Error('Preview unavailable');
  // Read bounded chunks before sending a response; no arbitrary HTML or script content types.
  const stream=object.Body as import('node:stream').Readable;
  const timer=setTimeout(()=>stream.destroy(new Error('Preview timed out')),timeout);
  try {
   if(!type || !['image/jpeg','image/png','image/webp','image/gif','image/avif','image/svg+xml'].includes(type) || Number(object.ContentLength)>10*1024*1024) throw new Error('Preview unavailable');
   let size=0;const chunks:Buffer[]=[];
   for await(const chunk of stream) { const bytes=Buffer.from(chunk);size+=bytes.length;if(size>10*1024*1024)throw new Error('Preview unavailable');chunks.push(bytes); }
   return {body:Buffer.concat(chunks),contentType:type};
  }finally{clearTimeout(timer);stream.destroy();}
 };
}
export function configuredPhotoDeleter(): PhotoDeleter | undefined {
 const config=configuredClient(true);if(!config)return undefined;const timeout=photoHttpTimeout();
 return async key=>{await config.client.send(new DeleteObjectCommand({Bucket:config.bucket,Key:key}),{abortSignal:AbortSignal.timeout(timeout)});};
}
