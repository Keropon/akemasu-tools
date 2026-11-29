// DecompileSeg.java - decompile functions given as "seg:off" (e.g. 1000:509a).
// Usage: analyzeHeadless ... -postScript DecompileSeg.java <outfile> <seg:off>...
import ghidra.app.script.GhidraScript;
import ghidra.app.decompiler.DecompInterface;
import ghidra.app.decompiler.DecompileResults;
import ghidra.program.model.address.Address;
import ghidra.program.model.listing.*;
import java.io.PrintWriter;

public class DecompileSeg extends GhidraScript {
    public void run() throws Exception {
        String[] args = getScriptArgs();
        PrintWriter w = new PrintWriter(args[0], "UTF-8");
        DecompInterface decomp = new DecompInterface();
        decomp.openProgram(currentProgram);
        for (int k = 1; k < args.length; k++) {
            Address a = currentProgram.getAddressFactory().getAddress(args[k]);
            FunctionManager fm = currentProgram.getFunctionManager();
            Function f = fm.getFunctionContaining(a);
            if (f == null) { w.println("/* no function at " + a + " */"); continue; }
            w.println("/* ===== " + f.getName() + " @ " + f.getEntryPoint() + " size=" + f.getBody().getNumAddresses() + " ===== */");
            DecompileResults res = decomp.decompileFunction(f, 120, monitor);
            if (res.decompileCompleted()) w.println(res.getDecompiledFunction().getC());
            else w.println("/* decompile failed: " + res.getErrorMessage() + " */");
            w.println();
        }
        decomp.dispose();
        w.close();
        println("WROTE " + args[0]);
    }
}