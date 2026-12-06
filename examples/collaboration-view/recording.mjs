// Capture the real Chromium viewport at its achievable cadence, then encode
// with actual monotonic timestamps. The 30fps MP4 is a resampled master, not
// a claim that CDP delivered 30 unique frames per second.
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { mkdtemp, mkdir, writeFile, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';

function exec(command,args,options={}){
  const result=spawnSync(command,args,{encoding:'utf8',timeout:180000,maxBuffer:4*1024*1024,...options});
  if(result.error)throw result.error;
  assert.equal(result.status,0,command+': '+result.stderr);
  return result.stdout;
}
export async function beginRecording(cdp,output,name){
  const out=resolve(output);
  const work=await mkdtemp(join(tmpdir(),'agentiplex-video-'));
  const started=performance.now(),frames=[],markers=[];
  let running=true, failure;
  const seconds=()=> (performance.now()-started)/1000;
  const task=(async()=>{
    try{
      while(running){
        const start=performance.now();
        const {data}=await cdp('Page.captureScreenshot',{format:'jpeg',quality:88,fromSurface:true,captureBeyondViewport:false,optimizeForSpeed:true});
        const file='frame-'+String(frames.length).padStart(6,'0')+'.jpg';
        const at=(start-started)/1000;
        await writeFile(join(work,file),Buffer.from(data,'base64'));
        frames.push({file,at});
        if(running)await delay(Math.max(0,1000/24-(performance.now()-start)));
      }
    }catch(error){failure=error;}
  })();
  return {
    mark(label,details={}){markers.push({label,at:seconds(),...details});},
    async finish({encode=true}={}){
      const duration=seconds();
      running=false;
      try{
        await task;
        if(!encode)return;
        if(failure)throw failure;
        assert(frames.length>=24,'Too few browser frames captured');
        // Concat uses frame durations in wall-clock time, not a slideshow or
        // a guessed uniform source FPS. Duplicate the final entry to retain
        // the intended final hold, and trim to the measured capture duration.
        let manifest='ffconcat version 1.0\n';
        for(let i=0;i<frames.length;i++){
          const start=i===0?0:frames[i].at;
          const end=frames[i+1]?.at??duration;
          manifest+="file '"+frames[i].file+"'\nduration "+Math.max(.001,end-start).toFixed(6)+"\n";
        }
        manifest+="file '"+frames.at(-1).file+"'\n";
        await writeFile(join(work,'frames.ffconcat'),manifest);
        const movie=join(out,name+'.mp4');
        exec('ffmpeg',['-hide_banner','-loglevel','error','-y','-threads','2','-f','concat','-safe','1','-i','frames.ffconcat',
          '-vf','fps=30,format=yuv420p','-t',duration.toFixed(3),'-c:v','libx264','-threads','2','-preset','fast','-crf','20','-movflags','+faststart',movie],{cwd:work});
        const probe=JSON.parse(exec('ffprobe',['-v','error','-show_entries','format=duration:stream=codec_name,width,height,avg_frame_rate','-of','json',movie]));
        assert.equal(probe.streams[0].codec_name,'h264');
        assert.equal(probe.streams[0].width,1920);assert.equal(probe.streams[0].height,1080);
        assert(Math.abs(Number(probe.format.duration)-duration)<.2,'Video duration differs from recording');
        const keyframes=join(out,name+'-keyframes');
        await mkdir(keyframes,{recursive:true});
        for(let i=0;i<markers.length;i++){
          const m=markers[i];
          const at=Math.min(duration-.15,m.at+.8);
          const filename='scene-'+String(i+1).padStart(2,'0')+'.png';
          exec('ffmpeg',['-hide_banner','-loglevel','error','-y','-ss',at.toFixed(3),'-i',movie,'-frames:v','1','-threads','1',join(keyframes,filename)]);
          m.keyframe=filename;m.keyframeAt=at;
        }
        exec('ffmpeg',['-hide_banner','-loglevel','error','-y','-framerate','1','-i',join(keyframes,'scene-%02d.png'),
          '-vf','scale=480:270:flags=lanczos,tile=3x'+Math.ceil(markers.length/3)+':padding=8:margin=8:color=0x0d1117','-frames:v','1','-threads','1',join(out,name+'-contact-sheet.png')]);
        if(name==='marketing-replay'){
          const filter='fps=12,scale=960:540:flags=lanczos';
          const palette=join(work,'palette.png');
          exec('ffmpeg',['-hide_banner','-loglevel','error','-y','-filter_threads','1','-i',movie,'-vf',filter+',palettegen=stats_mode=diff','-frames:v','1','-threads','1',palette]);
          exec('ffmpeg',['-hide_banner','-loglevel','error','-y','-filter_complex_threads','1','-i',movie,'-i',palette,'-filter_complex',
            '[0:v]'+filter+'[x];[x][1:v]paletteuse=dither=bayer:bayer_scale=3:diff_mode=rectangle','-loop','0',join(out,name+'.gif')]);
        }
        const report={source:'Actual Chromium viewport; timestamps are monotonic capture times',
          duration,sourceFrames:frames.length,averageSourceFps:frames.length/duration,encoded:probe,markers,
          frameTimes:frames.map(f=>Number(f.at.toFixed(4)))};
        await writeFile(join(out,name+'-recording.json'),JSON.stringify(report,null,2));
        console.log('Recorded '+name+': '+frames.length+' frames over '+duration.toFixed(2)+'s');
      }finally{await rm(work,{recursive:true,force:true});}
    },
  };
}
