package io.github.leexeo.cage.mobile;

import android.app.Activity;
import android.app.AlertDialog;
import android.app.Dialog;
import android.content.Intent;
import android.content.ClipData;
import android.content.res.ColorStateList;
import android.graphics.Bitmap;
import android.graphics.Color;
import android.graphics.Typeface;
import android.graphics.drawable.GradientDrawable;
import android.graphics.drawable.RippleDrawable;
import android.graphics.Matrix;
import android.graphics.Rect;
import android.graphics.pdf.PdfRenderer;
import android.net.Uri;
import android.os.Build;
import android.os.ParcelFileDescriptor;
import android.view.Gravity;
import android.view.View;
import android.view.Window;
import android.view.WindowInsets;
import android.webkit.CookieManager;
import android.webkit.ValueCallback;
import android.webkit.WebChromeClient;
import android.webkit.WebView;
import android.widget.*;
import androidx.core.content.FileProvider;
import androidx.webkit.JavaScriptReplyProxy;
import org.json.JSONObject;
import java.util.function.BooleanSupplier;
import java.util.function.Supplier;
import java.io.*;
import java.net.HttpURLConnection;
import java.net.URL;
import java.util.ArrayList;
import java.util.UUID;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;

final class WorkspaceFiles {
    static final int PICK=113, SAVE=114;
    private final Activity activity;
    private final Supplier<MobileTheme> currentTheme;
    private final ExecutorService worker=Executors.newSingleThreadExecutor();
    private ValueCallback<Uri[]> selected;
    private final LocalPdfPreview localPDF;
    private String saveURL, saveCookie;
    WorkspaceFiles(Activity activity, Supplier<MobileTheme> currentTheme){
        this.activity = activity;
        this.currentTheme = currentTheme;
        this.localPDF = new LocalPdfPreview(activity.getCacheDir());
        worker.execute(localPDF::cleanInterrupted);
    }
    void clearDraftPreview() { worker.execute(localPDF::clear); }
    void destroy(){if(selected!=null){selected.onReceiveValue(null);selected=null;}worker.execute(localPDF::clear);worker.shutdown();}
    WebChromeClient picker(final Uri origin){
        return new WebChromeClient(){
            @Override public boolean onShowFileChooser(WebView view,ValueCallback<Uri[]> callback,FileChooserParams params){
                Uri at=view.getUrl()==null?null:Uri.parse(view.getUrl());
                if(at==null||!sameOrigin(at,origin)||selected!=null){callback.onReceiveValue(null);return true;}
                selected=callback;
                Intent pick=new Intent(Intent.ACTION_OPEN_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE).setType("*/*");
                pick.putExtra(Intent.EXTRA_ALLOW_MULTIPLE,params.getMode()==FileChooserParams.MODE_OPEN_MULTIPLE);
                try{activity.startActivityForResult(pick,PICK);}catch(RuntimeException e){selected=null;callback.onReceiveValue(null);error("无法打开系统文件选择器");}
                return true;
            }
        };
    }
    private static boolean sameOrigin(Uri a,Uri b){return "http".equals(a.getScheme()) && "127.0.0.1".equals(a.getHost()) && a.getPort()==b.getPort() && a.getUserInfo()==null;}
    private boolean selectable(Uri u){return u!=null&&"content".equals(u.getScheme())&&u.getAuthority()!=null&&!u.getAuthority().startsWith(activity.getPackageName()+".");}
    void localPDF(WebView source, JSONObject command, JavaScriptReplyProxy reply, BooleanSupplier current) {
        String id = command.optString("id");
        worker.execute(() -> {
            if (command.optBoolean("cancel")) {
                localPDF.cancel(source, id);
                return;
            }
            try {
                File finished = localPDF.append(source, command);
                activity.runOnUiThread(() -> {
                    try {
                        if (!current.getAsBoolean()) {
                            if (finished != null) finished.delete();
                            return;
                        }
                        if (finished != null) pdf(finished);
                        pdfReceipt(reply, id, true);
                    } catch (Exception invalid) {
                        if (finished != null) finished.delete();
                        pdfReceipt(reply, id, false);
                    }
                });
            } catch (Exception failed) {
                localPDF.cancel(source, id);
                activity.runOnUiThread(() -> pdfReceipt(reply, id, false));
            }
        });
    }

    private static void pdfReceipt(JavaScriptReplyProxy reply, String id, boolean ok) {
        try {
            reply.postMessage(new JSONObject().put("action", "previewLocalPDF").put("id", id).put("ok", ok).toString());
        } catch (Exception gone) { /* The originating WebView may have been closed. */ }
    }
    void result(int code,int status,Intent data){
        if(code==PICK&&selected!=null){
            ArrayList<Uri> found=new ArrayList<>();
            if(status==Activity.RESULT_OK&&data!=null){
                if(selectable(data.getData()))found.add(data.getData());
                if(data.getClipData()!=null)for(int i=0;i<data.getClipData().getItemCount();i++){Uri u=data.getClipData().getItemAt(i).getUri();if(selectable(u)&&!found.contains(u))found.add(u);}
            }
            ValueCallback<Uri[]> cb=selected;selected=null;cb.onReceiveValue(found.isEmpty()?null:found.toArray(new Uri[0]));return;
        }
        if(code==SAVE){
            final String url=saveURL,cookie=saveCookie;saveURL=null;saveCookie=null;
            if(status!=Activity.RESULT_OK||data==null||!selectable(data.getData())||url==null)return;
            final Uri out=data.getData();worker.execute(()->{
                try(OutputStream os=activity.getContentResolver().openOutputStream(out,"w")){if(os==null)throw new IOException();copy(url,cookie,os);note("文件已保存");}
                catch(Exception e){error("保存未完成，请检查网络和手机空间");}
            });
        }
    }
    void export(String action,String url,String name,Uri origin){
        Uri u=Uri.parse(url);if(!sameOrigin(u,origin)||!"/link-file".equals(u.getPath())||name.isEmpty()||name.length()>255||name.contains("/")||name.contains("\\")||name.contains("\n")||name.contains("\r")||name.startsWith("."))return;
        String cookie=CookieManager.getInstance().getCookie(url);if(cookie==null){error("请重新连接后下载");return;}
        if("saveFile".equals(action)){
            if(saveURL!=null)return;saveURL=url;saveCookie=cookie;
            Intent i=new Intent(Intent.ACTION_CREATE_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE).setType(mime(name)).putExtra(Intent.EXTRA_TITLE,name);
            try{activity.startActivityForResult(i,SAVE);}catch(RuntimeException e){saveURL=null;saveCookie=null;error("无法选择保存位置");}return;
        }
        if(!"shareFile".equals(action)&&!"previewPDF".equals(action))return;
        worker.execute(()->{
            File dest=null;
            try{
                File base=new File(activity.getCacheDir(),"project-files");if(!base.exists()&&!base.mkdirs())throw new IOException();
                File[] old=base.listFiles();if(old!=null)for(File folder:old){if(folder.isDirectory()&&folder.lastModified()<System.currentTimeMillis()-86400000L){File[] entries=folder.listFiles();if(entries!=null)for(File q:entries)q.delete();folder.delete();}}
                File dir=new File(base,UUID.randomUUID().toString());if(!dir.mkdir())throw new IOException();
                dest=new File(dir,name);try(OutputStream os=new FileOutputStream(dest)){copy(url,cookie,os);}
                final File viewed=dest;activity.runOnUiThread(()->{if(activity.isDestroyed())return;
                    try{if("previewPDF".equals(action)){pdf(viewed);return;}
                        Uri uri=FileProvider.getUriForFile(activity,activity.getPackageName()+".updates",viewed);
                        Intent send=new Intent(Intent.ACTION_SEND).setType(mime(name)).putExtra(Intent.EXTRA_STREAM,uri).addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION);
                        send.setClipData(ClipData.newRawUri(name,uri));activity.startActivity(Intent.createChooser(send,"分享文件"));
                    }catch(Exception e){error("无法打开文件");}
                });
            }catch(Exception e){if(dest!=null)dest.delete();error("下载未完成，请重新连接后重试");}
        });
    }
    private static String mime(String name){
        String type=java.net.URLConnection.guessContentTypeFromName(name);return type==null?"application/octet-stream":type;
    }
    private static void copy(String url,String cookie,OutputStream out)throws IOException{
        HttpURLConnection c=(HttpURLConnection)new URL(url).openConnection(java.net.Proxy.NO_PROXY);
        c.setInstanceFollowRedirects(false);c.setConnectTimeout(15000);c.setReadTimeout(60000);c.setRequestProperty("Cookie",cookie);
        try{
            if(c.getResponseCode()!=200)throw new IOException();long n=0,expected=c.getContentLengthLong();
            try(InputStream in=c.getInputStream()){byte[] buf=new byte[65536];int count;while((count=in.read(buf))>=0){out.write(buf,0,count);n+=count;}}
            if(expected<0||n!=expected)throw new IOException();
        }finally{c.disconnect();}
    }
    private void note(String text){activity.runOnUiThread(()->Toast.makeText(activity,text,Toast.LENGTH_SHORT).show());}
    private void error(String text){activity.runOnUiThread(()->{if(!activity.isFinishing()&&!activity.isDestroyed())new AlertDialog.Builder(activity).setMessage(text).setPositiveButton("好",null).show();});}
    private int dp(int value) { return Math.round(value * activity.getResources().getDisplayMetrics().density); }
    private RippleDrawable readerControl(MobileTheme theme, int color) {
        GradientDrawable shape = new GradientDrawable();
        shape.setColor(color);
        shape.setCornerRadius(dp(12));
        return new RippleDrawable(ColorStateList.valueOf(theme.dark ? 0x24ffffff : 0x13000000), shape, null);
    }
    private ImageButton readerIcon(String resource, String title, MobileTheme theme) {
        ImageButton button = new ImageButton(activity);
        button.setContentDescription(title);
        button.setImageResource(activity.getResources().getIdentifier(resource, "drawable", activity.getPackageName()));
        button.setImageTintList(new ColorStateList(
            new int[][]{new int[]{-android.R.attr.state_enabled}, new int[]{}},
            new int[]{theme.line, theme.ink}));
        button.setScaleType(ImageView.ScaleType.CENTER);
        button.setBackground(readerControl(theme, theme.soft));
        return button;
    }
    private void pdf(File file)throws IOException{
        ParcelFileDescriptor fd=ParcelFileDescriptor.open(file,ParcelFileDescriptor.MODE_READ_ONLY);PdfRenderer renderer;
        try{renderer=new PdfRenderer(fd);}catch(Exception e){fd.close();throw new IOException(e);}
        MobileTheme theme = currentTheme.get();
        Dialog dialog = new Dialog(activity, theme.dark ? android.R.style.Theme_Material_NoActionBar : android.R.style.Theme_Material_Light_NoActionBar);
        LinearLayout box = new LinearLayout(activity);
        box.setOrientation(LinearLayout.VERTICAL);
        box.setBackgroundColor(theme.bg);
        Window window = dialog.getWindow();
        window.setStatusBarColor(theme.panel);
        window.setNavigationBarColor(theme.bg);
        View decor = window.getDecorView();
        int lightBars = View.SYSTEM_UI_FLAG_LIGHT_STATUS_BAR | View.SYSTEM_UI_FLAG_LIGHT_NAVIGATION_BAR;
        int flags = decor.getSystemUiVisibility() & ~lightBars;
        if (!theme.dark) flags |= lightBars;
        if (Build.VERSION.SDK_INT >= 30) window.setDecorFitsSystemWindows(false);
        else flags |= View.SYSTEM_UI_FLAG_LAYOUT_STABLE | View.SYSTEM_UI_FLAG_LAYOUT_FULLSCREEN | View.SYSTEM_UI_FLAG_LAYOUT_HIDE_NAVIGATION;
        decor.setSystemUiVisibility(flags);
        box.setOnApplyWindowInsetsListener((view, insets) -> {
            if (Build.VERSION.SDK_INT >= 30) {
                android.graphics.Insets safe = insets.getInsets(
                    WindowInsets.Type.systemBars() | WindowInsets.Type.displayCutout());
                view.setPadding(safe.left, safe.top, safe.right, safe.bottom);
            } else {
                view.setPadding(insets.getSystemWindowInsetLeft(), insets.getSystemWindowInsetTop(),
                    insets.getSystemWindowInsetRight(), insets.getSystemWindowInsetBottom());
            }
            return insets;
        });

        LinearLayout bar = new LinearLayout(activity);
        bar.setGravity(Gravity.CENTER_VERTICAL);
        bar.setBackgroundColor(theme.panel);
        bar.setPadding(dp(12), dp(6), dp(12), dp(6));
        box.addView(bar, -1, -2);
        ImageButton prev = readerIcon("cage_back", "上一页", theme);
        ImageButton next = readerIcon("cage_back", "下一页", theme);
        next.setRotation(180f);
        ImageButton close = readerIcon("cage_close", "关闭", theme);
        TextView label = new TextView(activity);
        label.setTextSize(15);
        label.setTextColor(theme.ink);
        label.setTypeface(Typeface.create("sans-serif-medium", Typeface.NORMAL));
        label.setGravity(Gravity.CENTER);
        label.setSingleLine(true);
        label.setPadding(dp(8), 0, dp(8), 0);
        label.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
        bar.addView(prev, dp(44), dp(44));
        bar.addView(label, -2, -2);
        bar.addView(next, dp(44), dp(44));
        bar.addView(new Space(activity),new LinearLayout.LayoutParams(0, 1, 1));
        Button size = new Button(activity);
        size.setTextColor(theme.ink);
        size.setTextSize(14);
        size.setTypeface(Typeface.create("sans-serif-medium", Typeface.NORMAL));
        size.setAllCaps(false);
        size.setMinWidth(0); size.setMinimumWidth(0);
        size.setPadding(dp(10), 0, dp(10), 0);
        size.setStateListAnimator(null);
        size.setBackground(readerControl(theme, theme.soft));
        size.setContentDescription("缩放");
        bar.addView(size, -2, dp(44));
        LinearLayout.LayoutParams closeParams = new LinearLayout.LayoutParams(dp(44),dp(44));
        closeParams.setMarginStart(dp(6));
        bar.addView(close, closeParams);
        View divider = new View(activity);
        divider.setBackgroundColor(theme.line);
        box.addView(divider,-1,dp(1));

        ScrollView scroll = new ScrollView(activity);
        scroll.setPadding(dp(8),dp(10),dp(8),dp(10));
        scroll.setClipToPadding(false);
        HorizontalScrollView horizontal = new HorizontalScrollView(activity);
        ImageView img = new ImageView(activity);
        horizontal.addView(img);
        scroll.addView(horizontal);
        box.addView(scroll,new LinearLayout.LayoutParams(-1,0,1));
        dialog.setContentView(box);
        final int[] page={0};final float[] zoom={1};final Bitmap[] displayed={null};
        Runnable draw=()->{
            if (!dialog.isShowing()) return;
            try(PdfRenderer.Page p=renderer.openPage(page[0])){
                int available=Math.max(1,scroll.getWidth()-scroll.getPaddingLeft()-scroll.getPaddingRight());
                float scale=Math.min(zoom[0]*available/(float)p.getWidth(),Math.min(3072f/p.getWidth(),4096f/p.getHeight()));
                int width=Math.max(1,(int)(p.getWidth()*scale)),height=Math.max(1,(int)(p.getHeight()*scale));
                if(width*(long)height>8000000L){float k=(float)Math.sqrt(8000000d/(width*(long)height));width=Math.max(1,(int)(width*k));height=Math.max(1,(int)(height*k));}
                Bitmap bm=Bitmap.createBitmap(width,height,Bitmap.Config.ARGB_8888);bm.eraseColor(Color.WHITE);
                Matrix m=new Matrix();m.setScale(width/(float)p.getWidth(),height/(float)p.getHeight());p.render(bm,new Rect(0,0,width,height),m,PdfRenderer.Page.RENDER_MODE_FOR_DISPLAY);
                Bitmap old=displayed[0];displayed[0]=bm;img.setImageBitmap(bm);img.getLayoutParams().width=width;img.getLayoutParams().height=height;img.requestLayout();
                if(old!=null)old.recycle();
                label.setText((page[0]+1)+" / "+renderer.getPageCount());
                size.setText(Math.round(zoom[0]*100)+"%");
                prev.setEnabled(page[0]>0);
                next.setEnabled(page[0]+1<renderer.getPageCount());
            }catch(RuntimeException e){dialog.dismiss();error("此 PDF 无法显示");}
        };
        size.setOnClickListener(v->{zoom[0]=zoom[0]>=2?1:zoom[0]+0.5f;draw.run();});
        prev.setOnClickListener(v->{page[0]--;scroll.scrollTo(0,0);horizontal.scrollTo(0,0);draw.run();});
        next.setOnClickListener(v->{page[0]++;scroll.scrollTo(0,0);horizontal.scrollTo(0,0);draw.run();});
        close.setOnClickListener(v->dialog.dismiss());
        scroll.addOnLayoutChangeListener((v,l,t,r,b,ol,ot,or,ob)->{
            if (r-l != or-ol) {scroll.removeCallbacks(draw);scroll.post(draw);}
        });
        dialog.setOnDismissListener(d->{scroll.removeCallbacks(draw);img.setImageDrawable(null);if(displayed[0]!=null)displayed[0].recycle();renderer.close();try{fd.close();}catch(IOException ignored){} file.delete();});
        dialog.show();box.requestApplyInsets();
    }
}
