import { S3Client, GetObjectCommand } from '@aws-sdk/client-s3';
import { getSignedUrl } from '@aws-sdk/s3-request-presigner';
export type PhotoSigner = (key: string) => Promise<string>;
export function configuredPhotoSigner(): PhotoSigner | undefined {
  const bucket=process.env.FRAME_PHOTO_BUCKET,region=process.env.AWS_REGION;
  if(!bucket || !region) return undefined;
  const endpoint=process.env.FRAME_S3_ENDPOINT;
  if(endpoint) {
    const url=new URL(endpoint);
    if(url.protocol!=='https:' || url.username || url.password || url.search || url.hash || url.pathname!=='/') throw new Error('FRAME_S3_ENDPOINT must be an HTTPS origin');
  }
  const client=new S3Client({region,endpoint,forcePathStyle:process.env.FRAME_S3_FORCE_PATH_STYLE==='true'});
  return key=>getSignedUrl(client,new GetObjectCommand({Bucket:bucket,Key:key,ResponseContentDisposition:'attachment'}),{expiresIn:60});
}
