// FindXrefsByData.java - find xrefs to a data address and decompile referencing functions
// Usage: FindXrefsByData.java <hexaddr...>
import ghidra.app.script.GhidraScript;
import ghidra.app.decompiler.DecompInterface;
import ghidra.app.decompiler.DecompileResults;
import ghidra.program.model.address.Address;
import ghidra.program.model.listing.Function;
import ghidra.program.model.listing.Instruction;
import ghidra.program.model.listing.Listing;
import ghidra.program.model.symbol.Reference;
import ghidra.program.model.symbol.ReferenceIterator;
import ghidra.program.model.data.DataType;

public class FindXrefsByData extends GhidraScript {
    @Override
    public void run() throws Exception {
        DecompInterface decomp = new DecompInterface();
        decomp.openProgram(currentProgram);
        Listing listing = currentProgram.getListing();
        for (String arg : getScriptArgs()) {
            long a = Long.decode(arg);
            Address addr = currentProgram.getAddressFactory().getDefaultAddressSpace().getAddress(a);
            println("===== xrefs to " + addr + " =====");
            ReferenceIterator it = currentProgram.getReferenceManager().getReferencesTo(addr);
            int n = 0;
            while (it.hasNext() && n < 30) {
                Reference r = it.next();
                Address from = r.getFromAddress();
                Function f = listing.getFunctionContaining(from);
                println("  ref from " + from + " @" + (f != null ? f.getName() + " " + f.getEntryPoint() : "no-func"));
                n++;
            }
            // also decompile any function that references it
            it = currentProgram.getReferenceManager().getReferencesTo(addr);
            while (it.hasNext()) {
                Reference r = it.next();
                Address from = r.getFromAddress();
                Function f = listing.getFunctionContaining(from);
                if (f != null) {
                    DecompileResults res = decomp.decompileFunction(f, 120, monitor);
                    if (res.decompileCompleted()) {
                        println("/* ==== " + f.getName() + " @ " + f.getEntryPoint() + " ==== */");
                        println(res.getDecompiledFunction().getC());
                    }
                }
            }
        }
        decomp.dispose();
    }
}